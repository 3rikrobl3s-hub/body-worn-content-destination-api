package server

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/ncw/swift/v2"
	"golang.org/x/crypto/bcrypt"
)

const (
	UserNameTag   = "X-Auth-User"
	PasswordTag   = "X-Auth-Key"
	TokenTag      = "X-Auth-Token"
	StorageUrlTag = "X-Storage-Url"

	RootAuthEndpoint    = "/auth/v1.0"
	RootStorageEndpoint = "/v1.0/abc"

	ContainerMeta = "X-Container-Meta-"
	ObjectMeta    = "X-Object-Meta-"
)

type Settings struct {
	StorageLocation         string
	Port                    string
	IPs                     []string
	UseHttps                bool
	Username                string
	Password                []byte
	plainPassword           string
	publicKey               string
	publicKeyID             string
	TokenSecret             []byte
	fullStoreAndReadSupport bool
	StorageBackend          string    `json:"StorageBackend,omitempty"`
	S3                      *S3Config `json:"S3,omitempty"`
}

// Config represents the contents of the connection file used to configure the SCU
type Config struct {
	ConnectionFileVersion string `json:"ConnectionFileVersion"`
	SiteName              string `json:"SiteName"`
	ApplicationName       string `json:"ApplicationName"`
	ApplicationVersion    string `json:"ApplicationVersion"`
	//	ApplicationUsersAllowed    int    `json:"ApplicationUsersAllowed"`
	//	ApplicationDevicesAllowed  int    `json:"ApplicationDevicesAllowed"`
	//	NTPServer                  string `json:"NTPServer"`
	AuthenticationTokenURI []string `json:"AuthenticationTokenURI"`
	HTTPSCertificate       []string `json:"HTTPSCertificate,omitempty"`
	//	AxisMSSAPIVersion          string `json:"AxisMSSAPIVersion"`
	BlobAPI         string `json:"BlobAPI"`
	BlobAPIKey      string `json:"BlobAPIKey"`
	BlobAPIUserName string `json:"BlobAPIUserName"`
	ContainerType   string `json:"ContainerType"`
	//	VideoEncoding              string `json:"VideoEncoding"`
	WantEncryption          bool   `json:"WantEncryption"`
	PublicKey               string `json:"PublicKey"`
	PublicKeyId             string `json:"PublicKeyId"`
	FullStoreAndReadSupport bool   `json:"FullStoreAndReadSupport"`
	//	PublicKeyRenewBy           string `json:"PublicKeyRenewBy"`
	//	WantRecordingLocationFiles bool   `json:"WantRecordingLocationFiles"`
	//	WantDeviceLocationFiles    bool   `json:"WantDeviceLocationFiles"`
	//	WantRecordingAuditLog      bool   `json:"WantRecordingAuditLog"`
	//	WantDeviceAuditLog         bool   `json:"WantDeviceAuditLog"`
	//	WantRecordingDescription   bool   `json:"WantRecordingDescription"`
	//	WantRecordingCategory      bool   `json:"WantRecordingCategory"`
	//	WantRecordingTags bool `json:"WantRecordingTags"`
}

type Server struct {
	scheme       string
	settings     *Settings
	settingsPath string
	storage      Storage
	queue        *JobQueue
	uploader     Uploader
	offload      bool
	httpServers  []*http.Server
	depsOnce     sync.Once
}

func New(settingsPath string) (*Server, error) {

	conf := Settings{}

	confFile, err := os.Open(filepath.Join(settingsPath, settingsFilename))
	if err != nil {
		return nil, err
	}
	defer confFile.Close()
	confBytes, err := io.ReadAll(confFile)
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(confBytes, &conf)
	if err != nil {
		return nil, err
	}
	applyEnvOverrides(&conf)

	s := &Server{settings: &conf, settingsPath: settingsPath}
	var initErr error
	s.depsOnce.Do(func() {
		initErr = s.initDeps()
	})
	if initErr != nil {
		return nil, initErr
	}
	return s, nil
}

func applyEnvOverrides(s *Settings) {
	if v := os.Getenv("STORAGE_BACKEND"); v != "" {
		s.StorageBackend = v
	}
	bucket := firstEnv("S3_BUCKET", "AWS_S3_BUCKET")
	region := firstEnv("S3_REGION", "AWS_REGION")
	prefix := os.Getenv("S3_PREFIX")
	endpoint := firstEnv("S3_ENDPOINT", "AWS_ENDPOINT_URL")
	if bucket == "" && region == "" && prefix == "" && endpoint == "" {
		return
	}
	if s.S3 == nil {
		s.S3 = &S3Config{}
	}
	if bucket != "" {
		s.S3.Bucket = bucket
	}
	if region != "" {
		s.S3.Region = region
	}
	if prefix != "" {
		s.S3.Prefix = prefix
	}
	if endpoint != "" {
		s.S3.Endpoint = endpoint
	}
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

func (s *Settings) S3Enabled() bool {
	if s == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(s.StorageBackend), "local") {
		return false
	}
	return s.S3 != nil && strings.TrimSpace(s.S3.Bucket) != ""
}

func (s *Settings) S3Prefix() string {
	if s == nil || s.S3 == nil {
		return ""
	}
	return strings.Trim(s.S3.Prefix, "/")
}

func (s *Server) initDeps() error {
	if s.settings == nil || s.settings.StorageLocation == "" {
		return errors.New("storage location is not configured")
	}
	if strings.EqualFold(strings.TrimSpace(s.settings.StorageBackend), "s3") && (s.settings.S3 == nil || strings.TrimSpace(s.settings.S3.Bucket) == "") {
		return errors.New("StorageBackend is s3 but S3.Bucket is empty")
	}
	if s.storage == nil {
		s.storage = NewLocalStorage(s.settings.StorageLocation)
	}
	s.offload = s.settings.S3Enabled()
	if s.uploader == nil {
		if s.offload {
			up, err := NewS3Uploader(s.settings.S3)
			if err != nil {
				return fmt.Errorf("s3 uploader: %w", err)
			}
			s.uploader = up
		} else {
			s.uploader = localIngestUploader{}
		}
	}
	if s.queue == nil {
		q, err := NewJobQueue(filepath.Join(s.settings.StorageLocation, queueDirName), s.storage, s.uploader, s.settings.S3Prefix(), s.offload)
		if err != nil {
			return err
		}
		s.queue = q
	}
	return nil
}

func (s *Server) ensureDeps() {
	s.depsOnce.Do(func() {
		if err := s.initDeps(); err != nil {
			logEvent(slog.LevelError, "storage init failed", "err", err, "outcome", "error")
		}
	})
}

func expectedMD5Hex(r *http.Request) string {
	if etag := r.Header.Get("ETag"); etag != "" {
		return strings.Trim(etag, `"`)
	}
	if cmd5 := r.Header.Get("Content-MD5"); cmd5 != "" {
		raw, err := base64.StdEncoding.DecodeString(cmd5)
		if err == nil && len(raw) == md5.Size {
			return hex.EncodeToString(raw)
		}
	}
	return ""
}

func newError(StatusCode int, Text string) *swift.Error {
	return &swift.Error{
		StatusCode: StatusCode,
		Text:       Text,
	}
}

func (s *Server) authentication(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	var username string
	var password string
	if len(r.Header[UserNameTag]) > 0 && len(r.Header[PasswordTag]) > 0 {
		username = r.Header[UserNameTag][0]
		password = r.Header[PasswordTag][0]
	} else {
		logEvent(slog.LevelError, "auth missing credentials", "request_id", requestIDFrom(r), "outcome", "unauthorized")
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	AccessToken, err := auth(username, password, s.settings.Username, s.settings.Password, s.settings.TokenSecret)
	if err != nil {
		logEvent(slog.LevelError, "authentication failed", "request_id", requestIDFrom(r), "user", username, "err", err, "outcome", "unauthorized")
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	w.Header().Set(TokenTag, AccessToken)
	w.Header().Set(StorageUrlTag, fmt.Sprintf(s.scheme+"%s%s", r.Host, RootStorageEndpoint))
	logEvent(slog.LevelInfo, "authenticated", "request_id", requestIDFrom(r), "user", username, "outcome", "ok")
}

func (s *Server) storageHandler(w http.ResponseWriter, r *http.Request) {
	s.ensureDeps()
	if s.storage == nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	if err := verifyToken(r.Header[TokenTag], s.settings.TokenSecret); err != nil {
		logEvent(slog.LevelError, "token verification failed", "request_id", requestIDFrom(r), "err", err, "outcome", "unauthorized")
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodHead:
		s.handleGetMetadata(w, r)
	case http.MethodPut:
		s.handleCreation(w, r)
	case http.MethodPost:
		s.handlePostMetadata(w, r)
	case http.MethodGet:
		s.handleGet(w, r)
	default:
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
	}
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	target := getTarget(r)
	if target != "System/Capabilities.json" && target != "System/Categories.json" {
		logEvent(slog.LevelError, "get forbidden", "request_id", requestIDFrom(r), "object", target, "outcome", "forbidden")
		e := swift.Forbidden
		http.Error(w, e.Text, e.StatusCode)
		return
	}
	data, err := s.storage.ReadFile(target)
	if err != nil {
		logEvent(slog.LevelError, "get object failed", "request_id", requestIDFrom(r), "object", target, "err", err, "outcome", "error")
		if os.IsNotExist(err) {
			e := swift.ObjectNotFound
			http.Error(w, e.Text, e.StatusCode)
			return
		}
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	digest := md5.New()
	digest.Write(data)
	hash := digest.Sum(nil)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Etag", fmt.Sprintf("%x", hash))
	_, err = w.Write(data)
	if err != nil {
		logEvent(slog.LevelError, "get write failed", "request_id", requestIDFrom(r), "object", target, "err", err, "outcome", "error")
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}

func (s *Server) handleGetMetadata(w http.ResponseWriter, r *http.Request) {
	target := getTarget(r)

	metaPath, container, err := s.getMetadataFilePath(target)
	var meta map[string]string
	if err == nil {
		meta, err = loadMetadata(metaPath)
		if err == nil {
			prefix := ObjectMeta
			if container {
				prefix = ContainerMeta
			}
			for k, v := range meta {
				w.Header().Set(prefix+k, url.PathEscape(v))
			}
			return
		}
	}

	logEvent(slog.LevelError, "metadata not found", "request_id", requestIDFrom(r), "object", target, "err", err, "outcome", "not_found")
	e := swift.ObjectNotFound
	if container {
		e = swift.ContainerNotFound
	}
	http.Error(w, e.Text, e.StatusCode)
}

func (s *Server) getMetadataFilePath(carrier string) (string, bool, error) {
	str := strings.Split(carrier, "/")
	container := true
	if len(str) > 2 {
		return "", container, errors.New("subdirectories aren't supported")
	}
	name := filepath.Join(str[0], str[0])
	if len(str) > 1 {
		name = name + "." + str[1]
		container = false
	}
	name = name + ".metadata.json"
	return filepath.Join(s.settings.StorageLocation, name), container, nil
}

func (s *Server) handleCreation(w http.ResponseWriter, r *http.Request) {
	target := getTarget(r)
	reqID := requestIDFrom(r)

	created := true
	parts := strings.Split(target, "/")
	switch len(parts) {
	case 1:
		var err error
		created, err = s.storage.CreateContainer(target)
		if err != nil {
			s.writeStorageError(w, r, target, "", err)
			return
		}
		logEvent(slog.LevelInfo, "container put", "request_id", reqID, "container", target, "outcome", createdOutcome(created))

	case 2:
		sum, err := s.storage.WriteObject(parts[0], parts[1], r.Body, expectedMD5Hex(r))
		if err != nil {
			s.writeStorageError(w, r, parts[0], parts[1], err)
			return
		}
		if sum != "" {
			w.Header().Set("Etag", sum)
		}
		created = true
		logEvent(slog.LevelInfo, "object put", "request_id", reqID, "container", parts[0], "object", parts[1], "etag", sum, "outcome", "created")

	default:
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	if e := s.handlePutMetadata(r, target); e != nil {
		http.Error(w, e.Text, e.StatusCode)
		return
	}
	if created {
		w.WriteHeader(http.StatusCreated)
	} else {
		w.WriteHeader(http.StatusAccepted)
	}
}

func createdOutcome(created bool) string {
	if created {
		return "created"
	}
	return "accepted"
}

func (s *Server) writeStorageError(w http.ResponseWriter, r *http.Request, container, object string, err error) {
	reqID := requestIDFrom(r)
	switch {
	case errors.Is(err, ErrIntegrityMismatch):
		logEvent(slog.LevelError, "object integrity failed", "request_id", reqID, "container", container, "object", object, "err", err, "outcome", "integrity_failed")
		http.Error(w, http.StatusText(http.StatusUnprocessableEntity), http.StatusUnprocessableEntity)
	case errors.Is(err, ErrInsufficientStorage):
		logEvent(slog.LevelError, "insufficient storage", "request_id", reqID, "container", container, "object", object, "err", err, "outcome", "insufficient_storage")
		http.Error(w, http.StatusText(http.StatusInsufficientStorage), http.StatusInsufficientStorage)
	case errors.Is(err, ErrContainerNotFound), os.IsNotExist(err):
		logEvent(slog.LevelError, "container not found", "request_id", reqID, "container", container, "object", object, "err", err, "outcome", "not_found")
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	default:
		logEvent(slog.LevelError, "storage write failed", "request_id", reqID, "container", container, "object", object, "err", err, "outcome", "error")
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}

func (s *Server) handlePutMetadata(r *http.Request, carrier string) *swift.Error {
	metaPath, container, err := s.getMetadataFilePath(carrier)
	if err != nil {
		logEvent(slog.LevelError, "metadata path invalid", "request_id", requestIDFrom(r), "object", carrier, "err", err, "outcome", "not_found")
		return swift.ContainerNotFound
	}
	newMeta := parseMetadata(r)
	if container {
		oldMeta, err := loadMetadata(metaPath)
		switch {
		case errors.Is(err, os.ErrNotExist):
			err2 := storeMetadata(metaPath, newMeta)
			if err2 != nil {
				logEvent(slog.LevelError, "store container metadata failed", "request_id", requestIDFrom(r), "container", carrier, "err", err2, "outcome", "error")
				return swift.ContainerNotFound
			}
			return nil
		case err != nil:
			logEvent(slog.LevelError, "container metadata corrupt", "request_id", requestIDFrom(r), "container", carrier, "err", err, "outcome", "recovered")
			err = backupMetadata(metaPath)
			if err != nil {
				logEvent(slog.LevelError, "metadata backup failed", "request_id", requestIDFrom(r), "container", carrier, "err", err, "outcome", "error")
			}
			storeMetadata(metaPath, newMeta)
			return nil
		}
		updateMetadata(oldMeta, newMeta)
		storeMetadata(metaPath, oldMeta)
		return nil
	} else {
		if s.storage != nil && !s.storage.ContainerExists(path.Dir(carrier)) {
			logEvent(slog.LevelError, "object container missing", "request_id", requestIDFrom(r), "object", carrier, "outcome", "not_found")
			return swift.ObjectNotFound
		}
		if s.storage == nil {
			if _, err := os.Stat(path.Dir(filepath.Join(s.settings.StorageLocation, carrier))); os.IsNotExist(err) {
				return swift.ObjectNotFound
			}
		}
		if err := storeMetadata(metaPath, newMeta); err != nil {
			logEvent(slog.LevelError, "store object metadata failed", "request_id", requestIDFrom(r), "object", carrier, "err", err, "outcome", "error")
			if errors.Is(err, ErrInsufficientStorage) {
				return newError(507, "Insufficient Storage")
			}
			return swift.ObjectCorrupted

		}
		return nil
	}
}

// getTarget returns the relative filepath of the request's target file
func getTarget(r *http.Request) string {
	target := r.URL.Path[len(RootStorageEndpoint)+1:]

	// Windows doesn't accept ":" in filepaths, it needs to be escaped
	target = strings.ReplaceAll(target, ":", "_")
	return target
}

func (s *Server) handlePostMetadata(w http.ResponseWriter, r *http.Request) {
	target := getTarget(r)
	reqID := requestIDFrom(r)
	logEvent(slog.LevelInfo, "metadata update", "request_id", reqID, "object", target, "outcome", "received")

	metafilename, container, err := s.getMetadataFilePath(target)

	if err != nil {
		logEvent(slog.LevelError, "metadata path invalid", "request_id", reqID, "object", target, "err", err, "outcome", "error")
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return

	}
	newMeta := parseMetadata(r)
	if container {
		oldMeta, err := loadMetadata(metafilename)
		switch err {
		case nil:
			updateMetadata(oldMeta, newMeta)
			storeMetadata(metafilename, oldMeta)
		default:
			switch err.(type) {
			case *os.PathError:
				err2 := storeMetadata(metafilename, newMeta)
				if err2 != nil {
					logEvent(slog.LevelError, "store container metadata failed", "request_id", reqID, "container", target, "err", err2, "outcome", "not_found")
					http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
					return
				}
				logEvent(slog.LevelError, "container metadata missing", "request_id", reqID, "container", target, "err", err, "outcome", "created")
			default:
				logEvent(slog.LevelError, "container metadata corrupt", "request_id", reqID, "container", target, "err", err, "outcome", "recovered")
				err = backupMetadata(metafilename)
				if err != nil {
					logEvent(slog.LevelError, "metadata backup failed", "request_id", reqID, "container", target, "err", err, "outcome", "error")
				}
				storeMetadata(metafilename, newMeta)
			}
		}
		if newMeta["Status"] == "Complete" {
			s.markContainerComplete(r, target)
		}
		w.WriteHeader(http.StatusNoContent)
	} else {
		if s.storage != nil && !s.storage.Exists(target) {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			logEvent(slog.LevelError, "object missing", "request_id", reqID, "object", target, "outcome", "not_found")
			return
		}
		if s.storage == nil {
			if _, err := os.Stat(filepath.Join(s.settings.StorageLocation, target)); os.IsNotExist(err) {
				http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
				logEvent(slog.LevelError, "object missing", "request_id", reqID, "object", target, "err", err, "outcome", "not_found")
				return
			}
		}
		if err := storeMetadata(metafilename, newMeta); err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		} else {
			w.WriteHeader(http.StatusAccepted)
		}
	}
}

func (s *Server) markContainerComplete(r *http.Request, container string) {
	reqID := requestIDFrom(r)
	if s.storage != nil {
		if err := s.storage.WriteCompleteMarker(container); err != nil {
			logEvent(slog.LevelError, "complete marker failed", "request_id", reqID, "container", container, "err", err, "outcome", "error")
			return
		}
	} else {
		if err := atomicWriteFile(filepath.Join(s.settings.StorageLocation, container, CompleteMarkerName), nil); err != nil {
			logEvent(slog.LevelError, "complete marker failed", "request_id", reqID, "container", container, "err", err, "outcome", "error")
			return
		}
	}
	logEvent(slog.LevelInfo, "complete marker written", "request_id", reqID, "container", container, "outcome", "complete")
	if s.queue != nil {
		if err := s.queue.Enqueue(container); err != nil {
			logEvent(slog.LevelError, "enqueue ingest job failed", "request_id", reqID, "container", container, "err", err, "outcome", "error")
			return
		}
		logEvent(slog.LevelInfo, "ingest job enqueued", "request_id", reqID, "container", container, "outcome", "enqueued")
	}
}

// TODO maybe make sure that there can be multiple backupfiles
func backupMetadata(metadatapath string) error {
	data, err := os.ReadFile(metadatapath)
	if err != nil {
		return err
	}
	return atomicWriteFile(metadatapath+".bac", data)
}

func URLDecode(s string) string {
	us, err := url.PathUnescape(s)
	if err != nil {
		logEvent(slog.LevelWarn, "url decode failed", "value", s, "outcome", "passthrough")
		return s
	}
	return us
}

func parseMetadata(r *http.Request) map[string]string {
	metadata := map[string]string{}
	for k, v := range r.Header {
		if len(k) > len(ContainerMeta) && strings.HasPrefix(k, ContainerMeta) {
			metadata[strings.TrimPrefix(k, ContainerMeta)] = URLDecode(v[0])
		} else if len(k) > len(ObjectMeta) && strings.HasPrefix(k, ObjectMeta) {
			metadata[strings.TrimPrefix(k, ObjectMeta)] = URLDecode(v[0])
		}
	}
	return metadata
}

func loadMetadata(filename string) (map[string]string, error) {
	jsonFile, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer jsonFile.Close()
	byteValue, err := io.ReadAll(jsonFile)
	if err != nil {
		return nil, err
	}
	result := map[string]string{}
	err = json.Unmarshal([]byte(byteValue), &result)
	return result, err
}

func updateMetadata(oldMeta, newMeta map[string]string) {
	for k, v := range newMeta {
		if v != "" {
			oldMeta[k] = v
		} else {
			delete(oldMeta, k)
		}
	}
}

func storeMetadata(name string, metadata map[string]string) error {
	jsonString, err := json.MarshalIndent(metadata, "", "")
	if err != nil {
		logEvent(slog.LevelError, "marshal metadata failed", "err", err, "outcome", "error")
		return err
	}
	if err := atomicWriteFile(name, jsonString); err != nil {
		logEvent(slog.LevelError, "write metadata failed", "path", name, "err", err, "outcome", "error")
		return err
	}
	return nil
}

func auth(inputUser, inputPwd, storedUser string, storedPass, tokenSecret []byte) (string, error) {

	if inputUser != storedUser {
		return "", errors.New("access denied, you don't have permission to access this server")
	}

	err := bcrypt.CompareHashAndPassword(storedPass, []byte(inputPwd))
	if err != nil {
		return "", errors.New("access denied, you don't have permission to access this server")
	}

	return createToken(tokenSecret)
}

// createToken generates a JWT token. It does not have to be JWT. It could be
// anything representable as a string.
func createToken(tokenSecret []byte) (string, error) {

	// Create claims
	claims := &jwt.StandardClaims{
		ExpiresAt: time.Now().Add(time.Minute * 15).Unix(),
	}

	// Create token
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	// Sign token
	tokenString, err := token.SignedString(tokenSecret)
	if err != nil {
		return "", err
	}
	return tokenString, nil
}

func verifyToken(tokenString []string, tokenSecret []byte) error {

	if len(tokenString) == 0 {
		return errors.New("cannot verify empty token")
	}

	// Parse token
	token, err := jwt.ParseWithClaims(tokenString[0], &jwt.StandardClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}

		return tokenSecret, nil
	})
	if err != nil {
		return fmt.Errorf("failed to parse Token: %v", err)
	}

	// Validate token
	// For a token to be valid it has to be signed by tokenSecret and not yet
	// having reached its expiry time (as per StandardClaims.ExpiresAt).
	if _, ok := token.Claims.(*jwt.StandardClaims); ok && token.Valid {
		return nil
	}
	return errors.New("failed to validate token")
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(RootAuthEndpoint, s.authentication)
	mux.HandleFunc(RootStorageEndpoint+"/", s.storageHandler)
	mux.HandleFunc(HealthEndpoint, s.handleHealth)
	mux.HandleFunc(LivenessEndpoint, s.handleLiveness)
	mux.HandleFunc(ReadinessEndpoint, s.handleReadiness)
	return withRequestID(logRequestResponse(returnStatusFromEnv(mux)))
}

func (s *Server) newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
}

func (s *Server) Shutdown(ctx context.Context) error {
	var first error
	for _, srv := range s.httpServers {
		if err := srv.Shutdown(ctx); err != nil && first == nil {
			first = err
		}
	}
	if s.queue != nil {
		s.queue.Stop()
	}
	return first
}

func (s *Server) Run(exit chan struct{}) {
	s.ensureDeps()
	handler := s.Handler()

	if s.settings.UseHttps {
		s.scheme = "https://"
	} else {
		s.scheme = "http://"
	}

	for i, ip := range s.settings.IPs {
		addr := ip + ":" + s.settings.Port
		srv := s.newHTTPServer(addr, handler)
		s.httpServers = append(s.httpServers, srv)
		logEvent(slog.LevelInfo, "server listening", "addr", addr, "https", s.settings.UseHttps, "outcome", "listen")
		go func(srv *http.Server, index int) {
			var err error
			if s.settings.UseHttps {
				err = srv.ListenAndServeTLS(
					filepath.Join(s.settingsPath, buildCertName(index)),
					filepath.Join(s.settingsPath, buildKeyName(index)),
				)
			} else {
				err = srv.ListenAndServe()
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				logEvent(slog.LevelError, "server failed", "addr", srv.Addr, "err", err, "outcome", "error")
			}
		}(srv, i)
	}

	if s.queue != nil {
		s.queue.Start()
	}

	<-exit
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		logEvent(slog.LevelError, "graceful shutdown failed", "err", err, "outcome", "error")
	} else {
		logEvent(slog.LevelInfo, "server stopped", "outcome", "shutdown")
	}
}
