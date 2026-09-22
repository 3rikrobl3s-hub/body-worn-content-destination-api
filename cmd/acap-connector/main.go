// Command acap-connector runs the on-camera session against hq-ingest.
// One Object Analytics event is enrolled, published, and followed by its clip.
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/camera"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/relay"
)

func main() {
	hqURL := flag.String("hq", "http://127.0.0.1:8090", "hq-ingest base URL")
	tenant := flag.String("tenant", "harbor", "tenant id")
	site := flag.String("site", "dock4", "site id")
	cam := flag.String("camera", "yard-n", "camera id")
	class := flag.String("class", "human", "object class")
	zone := flag.String("zone", "north", "detection zone")
	queuePath := flag.String("queue", filepath.Join(os.TempDir(), "hqconnect-queue.json"), "durable queue file")
	flag.Parse()

	id := protocol.Identity{TenantID: *tenant, SiteID: *site, CameraID: *cam}
	if !id.Valid() {
		log.Fatal("tenant, site, and camera must be non-empty path segments")
	}
	client := &relay.Client{Base: *hqURL, ID: id}
	q, err := camera.OpenQueue(*queuePath)
	if err != nil {
		log.Fatal(err)
	}
	conn := camera.New(camera.Config{
		ID:    id,
		Link:  client,
		Up:    client,
		Queue: q,
		Streams: &camera.Streams{
			MosaicURL: "rtsp://10.0.0.8/axis-media/media.amp?profile=mosaic",
			DetailURL: "rtsp://10.0.0.8/axis-media/media.amp?profile=detail",
		},
	})
	if err := conn.Enroll(); err != nil {
		log.Fatal(err)
	}
	if err := conn.HandleOA(camera.OAEvent{Class: *class, Zone: *zone, Active: true, At: time.Now().UTC()}); err != nil {
		log.Fatal(err)
	}
	log.Printf("enrolled %s and pushed %s/%s", id.CN(), *class, *zone)
}
