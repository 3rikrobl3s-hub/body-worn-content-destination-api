// Command acap-connector is the on-camera HQ Connect process.
// Installed under /usr/local/packages/hqconnect/ it runs until stopped.
// From a lab shell it sends one event and exits, unless -serve is set.
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/camera"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/device"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/relay"
)

func main() {
	serve := flag.Bool("serve", false, "run until stopped: enroll, heartbeat, local Object Analytics listener")
	hqURL := flag.String("hq", "http://127.0.0.1:8090", "hq-ingest base URL")
	tenant := flag.String("tenant", "", "tenant id")
	site := flag.String("site", "", "site id")
	cam := flag.String("camera", "", "camera id")
	class := flag.String("class", "human", "object class for one-shot mode")
	zone := flag.String("zone", "north", "detection zone for one-shot mode")
	queuePath := flag.String("queue", filepath.Join(os.TempDir(), "hqconnect-queue.json"), "durable queue file")
	configPath := flag.String("config", "", "JSON settings file")
	listen := flag.String("listen", "127.0.0.1:5780", "loopback address for Object Analytics posts")
	mosaic := flag.String("mosaic", "", "mosaic RTSP URL")
	detail := flag.String("detail", "", "detail RTSP URL")
	vapixBase := flag.String("vapix", "", "camera VAPIX base URL, usually http://127.0.0.1")
	vapixUser := flag.String("vapix-user", "", "local VAPIX user")
	vapixPass := flag.String("vapix-pass", "", "local VAPIX password")
	flag.Parse()

	exe, _ := os.Executable()
	if !*serve && !device.Resident(exe) {
		runOnce(*hqURL, *tenant, *site, *cam, *class, *zone, *queuePath, *mosaic, *detail)
		return
	}
	if err := runServe(exe, explicitFlags(), settingsFromFlags(*hqURL, *tenant, *site, *cam, *queuePath, *configPath, *listen, *mosaic, *detail, *vapixBase, *vapixUser, *vapixPass)); err != nil {
		log.Fatal(err)
	}
}

func explicitFlags() map[string]bool {
	set := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

func settingsFromFlags(hq, tenant, site, cam, queue, config, listen, mosaic, detail, vapix, user, pass string) device.Settings {
	return device.Settings{
		HQ: hq, Tenant: tenant, Site: site, Camera: cam,
		QueuePath: queue, Listen: listen, MosaicURL: mosaic, DetailURL: detail,
		VAPIXBase: vapix, VAPIXUser: user, VAPIXPass: pass,
	}
}

func runOnce(hq, tenant, site, cam, class, zone, queue, mosaic, detail string) {
	if tenant == "" {
		tenant = "harbor"
	}
	if site == "" {
		site = "dock4"
	}
	if cam == "" {
		cam = "yard-n"
	}
	id := protocol.Identity{TenantID: tenant, SiteID: site, CameraID: cam}
	if !id.Valid() {
		log.Fatal("tenant, site, and camera must be non-empty path segments")
	}
	conn := connect(id, hq, queue, mosaic, detail, nil)
	if err := conn.Enroll(); err != nil {
		log.Fatal(err)
	}
	if err := conn.HandleOA(camera.OAEvent{Class: class, Zone: zone, Active: true, At: time.Now().UTC()}); err != nil {
		log.Fatal(err)
	}
	log.Printf("enrolled %s and pushed %s/%s", id.CN(), class, zone)
}

func runServe(exe string, explicit map[string]bool, flags device.Settings) error {
	cfg := flags
	filePath := os.Getenv("HQCONNECT_CONFIG")
	if explicit["config"] {
		filePath = flagValue("config")
	}
	if filePath == "" && device.Resident(exe) {
		filePath = filepath.Join(filepath.Dir(exe), "localdata", "config.json")
	}
	file, err := device.LoadFile(filePath)
	if err != nil {
		return err
	}
	params := map[string]string{}
	user := pick(explicit["vapix-user"], flags.VAPIXUser, os.Getenv("HQCONNECT_VAPIX_USER"), "", file.VAPIXUser)
	pass := pick(explicit["vapix-pass"], flags.VAPIXPass, os.Getenv("HQCONNECT_VAPIX_PASS"), "", file.VAPIXPass)
	base := pick(explicit["vapix"], flags.VAPIXBase, os.Getenv("HQCONNECT_VAPIX"), "", file.VAPIXBase)
	if user != "" {
		if base == "" {
			base = "http://127.0.0.1"
		}
		if got, err := device.FetchParams(&http.Client{Timeout: 5 * time.Second}, base, user, pass); err != nil {
			log.Printf("param.cgi: %v", err)
		} else {
			params = got
		}
	}
	cfg.HQ = pick(explicit["hq"], flags.HQ, os.Getenv("HQCONNECT_HQ"), params["HqEndpoint"], file.HQ)
	cfg.Tenant = pick(explicit["tenant"], flags.Tenant, os.Getenv("HQCONNECT_TENANT"), params["Tenant"], file.Tenant)
	cfg.Site = pick(explicit["site"], flags.Site, os.Getenv("HQCONNECT_SITE"), params["Site"], file.Site)
	cfg.Camera = pick(explicit["camera"], flags.Camera, os.Getenv("HQCONNECT_CAMERA"), params["Camera"], file.Camera)
	cfg.MosaicURL = pick(explicit["mosaic"], flags.MosaicURL, os.Getenv("HQCONNECT_MOSAIC"), params["MosaicURL"], file.MosaicURL)
	cfg.DetailURL = pick(explicit["detail"], flags.DetailURL, os.Getenv("HQCONNECT_DETAIL"), params["DetailURL"], file.DetailURL)
	cfg.Listen = pick(explicit["listen"], flags.Listen, os.Getenv("HQCONNECT_LISTEN"), "", file.Listen)
	cfg.QueuePath = pick(explicit["queue"], flags.QueuePath, os.Getenv("HQCONNECT_QUEUE"), "", "")
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:5780"
	}
	if device.Resident(exe) && !explicit["queue"] && os.Getenv("HQCONNECT_QUEUE") == "" {
		cfg.QueuePath = filepath.Join(filepath.Dir(exe), "localdata", "queue.json")
	}
	if cfg.MosaicURL == "" {
		cfg.MosaicURL = "rtsp://127.0.0.1/axis-media/media.amp?profile=mosaic"
	}
	if cfg.DetailURL == "" {
		cfg.DetailURL = "rtsp://127.0.0.1/axis-media/media.amp?profile=detail"
	}
	id := protocol.Identity{TenantID: cfg.Tenant, SiteID: cfg.Site, CameraID: cfg.Camera}
	if !id.Valid() {
		log.Fatal("tenant, site, and camera must be set via flags, config file, or ACAP parameters")
	}
	if err := os.MkdirAll(filepath.Dir(cfg.QueuePath), 0o755); err != nil {
		return err
	}
	var exp camera.Exporter = &camera.SDRecorder{}
	if base != "" || user != "" || device.Resident(exe) {
		if base == "" {
			base = "http://127.0.0.1"
		}
		exp = &device.VAPIX{
			Base: base, User: user, Password: pass,
			Client: &http.Client{Timeout: 30 * time.Second},
		}
	}
	conn := connect(id, cfg.HQ, cfg.QueuePath, cfg.MosaicURL, cfg.DetailURL, exp)
	log.Printf("hq connect %s -> %s listening on %s", id.CN(), cfg.HQ, cfg.Listen)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return device.Run(ctx, conn, cfg.Listen, 30*time.Second)
}

func flagValue(name string) string {
	f := flag.Lookup(name)
	if f == nil {
		return ""
	}
	return f.Value.String()
}

func pick(explicit bool, flagVal, envVal, paramVal, fileVal string) string {
	if explicit {
		return flagVal
	}
	return device.First(envVal, paramVal, fileVal, flagVal)
}

func connect(id protocol.Identity, hq, queue, mosaic, detail string, exp camera.Exporter) *camera.Connector {
	if mosaic == "" {
		mosaic = "rtsp://10.0.0.8/axis-media/media.amp?profile=mosaic"
	}
	if detail == "" {
		detail = "rtsp://10.0.0.8/axis-media/media.amp?profile=detail"
	}
	q, err := camera.OpenQueue(queue)
	if err != nil {
		log.Fatal(err)
	}
	client := &relay.Client{Base: hq, ID: id}
	if exp == nil {
		exp = &camera.SDRecorder{}
	}
	return camera.New(camera.Config{
		ID: id, Link: client, Up: client, Exp: exp, Queue: q,
		Streams: &camera.Streams{MosaicURL: mosaic, DetailURL: detail},
	})
}
