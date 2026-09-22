package device

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Settings is everything the on-camera process needs to reach HQ.
type Settings struct {
	HQ        string
	Tenant    string
	Site      string
	Camera    string
	MosaicURL string
	DetailURL string
	QueuePath string
	Listen    string
	VAPIXBase string
	VAPIXUser string
	VAPIXPass string
	Heartbeat time.Duration
}

// Resident reports whether exe is the installed ACAP binary.
func Resident(exe string) bool {
	return strings.Contains(exe, "/usr/local/packages/hqconnect/")
}

// ParseParams reads a param.cgi list body. Keys are the final path segment.
func ParseParams(body string) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := line[:eq]
		if i := strings.LastIndexByte(key, '.'); i >= 0 {
			key = key[i+1:]
		}
		out[key] = line[eq+1:]
	}
	return out
}

// FetchParams lists the hqconnect parameter group on the camera.
func FetchParams(client *http.Client, base, user, pass string) (map[string]string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/axis-cgi/param.cgi")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("action", "list")
	q.Set("group", "root.hqconnect")
	u.RawQuery = q.Encode()
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("param.cgi %s", resp.Status)
	}
	return ParseParams(string(b)), nil
}

type fileSettings struct {
	HQ        string `json:"hq"`
	Tenant    string `json:"tenant"`
	Site      string `json:"site"`
	Camera    string `json:"camera"`
	MosaicURL string `json:"mosaicUrl"`
	DetailURL string `json:"detailUrl"`
	VAPIXUser string `json:"vapixUser"`
	VAPIXPass string `json:"vapixPass"`
	VAPIXBase string `json:"vapixBase"`
	Listen    string `json:"listen"`
}

// LoadFile reads a JSON settings file. A missing file yields a zero Settings.
func LoadFile(path string) (Settings, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Settings{}, nil
		}
		return Settings{}, err
	}
	var f fileSettings
	if err := json.Unmarshal(b, &f); err != nil {
		return Settings{}, err
	}
	return Settings{
		HQ: f.HQ, Tenant: f.Tenant, Site: f.Site, Camera: f.Camera,
		MosaicURL: f.MosaicURL, DetailURL: f.DetailURL,
		VAPIXUser: f.VAPIXUser, VAPIXPass: f.VAPIXPass, VAPIXBase: f.VAPIXBase,
		Listen: f.Listen,
	}, nil
}

// ApplyParams copies known ACAP parameters onto dst when the parameter is non-empty.
func ApplyParams(dst *Settings, params map[string]string) {
	set := func(cur *string, key string) {
		if v := strings.TrimSpace(params[key]); v != "" {
			*cur = v
		}
	}
	set(&dst.HQ, "HqEndpoint")
	set(&dst.Tenant, "Tenant")
	set(&dst.Site, "Site")
	set(&dst.Camera, "Camera")
	set(&dst.MosaicURL, "MosaicURL")
	set(&dst.DetailURL, "DetailURL")
}

// First returns the first non-empty string.
func First(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
