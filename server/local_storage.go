package server

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// LocalStorage stores Swift containers and objects on disk.
type LocalStorage struct {
	root string
}

func NewLocalStorage(root string) *LocalStorage {
	return &LocalStorage{root: root}
}

func (l *LocalStorage) Root() string {
	return l.root
}

func (l *LocalStorage) abs(relPath string) (string, error) {
	if relPath == "" {
		return "", fmt.Errorf("empty path")
	}
	cleaned := filepath.Clean(relPath)
	if cleaned == "." || cleaned == string(filepath.Separator) {
		return "", fmt.Errorf("invalid path")
	}
	if filepath.IsAbs(cleaned) {
		rel, err := filepath.Rel(l.root, cleaned)
		if err != nil {
			return "", err
		}
		cleaned = rel
	}
	if strings.HasPrefix(cleaned, "..") {
		return "", fmt.Errorf("path escapes storage root")
	}
	return filepath.Join(l.root, cleaned), nil
}

func (l *LocalStorage) CreateContainer(name string) (bool, error) {
	dest, err := l.abs(name)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(dest); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, mapStorageError(err)
	}
	if err := os.Mkdir(dest, dirPerm); err != nil {
		if os.IsExist(err) {
			return false, nil
		}
		return false, mapStorageError(err)
	}
	return true, nil
}

func (l *LocalStorage) ContainerExists(name string) bool {
	dest, err := l.abs(name)
	if err != nil {
		return false
	}
	st, err := os.Stat(dest)
	return err == nil && st.IsDir()
}

func (l *LocalStorage) WriteObject(container, object string, r io.Reader, expectedMD5Hex string) (string, error) {
	dest, err := l.abs(filepath.Join(container, object))
	if err != nil {
		return "", err
	}
	if !l.ContainerExists(container) {
		return "", ErrContainerNotFound
	}
	return atomicWriteFromReader(dest, r, expectedMD5Hex)
}

func (l *LocalStorage) ReadFile(relPath string) ([]byte, error) {
	dest, err := l.abs(relPath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (l *LocalStorage) WriteFileAtomic(relPath string, data []byte) error {
	dest, err := l.abs(relPath)
	if err != nil {
		return err
	}
	return atomicWriteFile(dest, data)
}

func (l *LocalStorage) Exists(relPath string) bool {
	dest, err := l.abs(relPath)
	if err != nil {
		return false
	}
	_, err = os.Stat(dest)
	return err == nil
}

func (l *LocalStorage) Open(relPath string) (io.ReadCloser, int64, error) {
	dest, err := l.abs(relPath)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(dest)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

func (l *LocalStorage) ListObjects(container string) ([]string, error) {
	dest, err := l.abs(container)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if isTransientName(name) {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

func (l *LocalStorage) ListContainers() ([]string, error) {
	entries, err := os.ReadDir(l.root)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

func (l *LocalStorage) WriteCompleteMarker(container string) error {
	dest, err := l.abs(filepath.Join(container, CompleteMarkerName))
	if err != nil {
		return err
	}
	if !l.ContainerExists(container) {
		return ErrContainerNotFound
	}
	return atomicWriteFile(dest, nil)
}

func (l *LocalStorage) HealthCheck() error {
	st, err := os.Stat(l.root)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("storage root is not a directory")
	}
	f, err := os.CreateTemp(l.root, ".health-*")
	if err != nil {
		return mapStorageError(err)
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.Write([]byte("ok")); err != nil {
		f.Close()
		return mapStorageError(err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func isTransientName(name string) bool {
	if strings.HasPrefix(name, ".tmp-") || strings.HasPrefix(name, ".health-") {
		return true
	}
	return false
}

func atomicWriteFile(dest string, data []byte) error {
	_, err := atomicWriteFromReader(dest, bytes.NewReader(data), "")
	return err
}

func atomicWriteFromReader(dest string, r io.Reader, expectedMD5Hex string) (string, error) {
	dir := filepath.Dir(dest)
	if _, err := os.Stat(dir); err != nil {
		return "", mapStorageError(err)
	}

	tmp, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(dest)+"-*")
	if err != nil {
		return "", mapStorageError(err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(filePerm); err != nil {
		return "", err
	}

	h := md5.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), r); err != nil {
		return "", mapStorageError(err)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if expectedMD5Hex != "" && !strings.EqualFold(strings.Trim(expectedMD5Hex, `"`), sum) {
		return "", ErrIntegrityMismatch
	}

	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	if err := os.Rename(tmpName, dest); err != nil {
		return "", mapStorageError(err)
	}
	cleanup = false
	syncDir(dir)
	return sum, nil
}

func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	d.Close()
}
