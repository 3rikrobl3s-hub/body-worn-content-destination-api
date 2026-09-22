package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/camera"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/hq"
	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

func TestHTTPSmokeAlertThenClip(t *testing.T) {
	svc := hq.NewService()
	srv := httptest.NewServer(svc.Handler())
	defer srv.Close()

	id := protocol.Identity{TenantID: "harbor", SiteID: "dock4", CameraID: "yard-n"}
	client := &Client{Base: srv.URL, ID: id}
	q, err := camera.OpenQueue(filepath.Join(t.TempDir(), "q.json"))
	if err != nil {
		t.Fatal(err)
	}
	c := camera.New(camera.Config{
		ID: id, Link: client, Up: client, Queue: q,
		Streams: &camera.Streams{
			MosaicURL: "rtsp://10.0.0.8/axis-media/media.amp?profile=mosaic",
			DetailURL: "rtsp://10.0.0.8/axis-media/media.amp?profile=detail",
		},
	})
	if err := c.Enroll(); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 21, 7, 10, 0, 0, time.UTC)
	if err := c.HandleOA(camera.OAEvent{Class: "human", Zone: "north", Active: true, At: at}); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/alerts?tenant=harbor", nil)
	req.Header.Set("Authorization", "Bearer "+hq.DevAdmin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
	var rows []hq.Alert
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ClipStatus != protocol.ClipReady || rows[0].Class != "human" {
		t.Fatalf("%+v", rows)
	}

	other := id
	other.SiteID = "prairie"
	bad := &Client{Base: srv.URL, ID: id}
	err = bad.Publish(protocol.UpTopic(other, protocol.KindAlertCreated), []byte(`{"localAlertId":"x"}`))
	if err == nil {
		t.Fatal("expected acl rejection")
	}

	desired := map[string]any{
		"tenantId": id.TenantID, "siteId": id.SiteID, "cameraId": id.CameraID,
		"state": protocol.DesiredState{Zones: []protocol.OAZone{{Name: "north", Sensitivity: 40}}, MaxClipUploads: 1},
	}
	buf, _ := json.Marshal(desired)
	dreq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/desired", bytes.NewReader(buf))
	dreq.Header.Set("Authorization", "Bearer "+hq.DevAdmin)
	dresp, err := http.DefaultClient.Do(dreq)
	if err != nil {
		t.Fatal(err)
	}
	dresp.Body.Close()
	if dresp.StatusCode != http.StatusNoContent {
		t.Fatal(dresp.Status)
	}
	greq, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/desired", nil)
	greq.Header.Set("X-Client-CN", id.CN())
	gresp, err := http.DefaultClient.Do(greq)
	if err != nil {
		t.Fatal(err)
	}
	defer gresp.Body.Close()
	var got protocol.DesiredState
	if err := json.NewDecoder(gresp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Zones) != 1 || got.Zones[0].Name != "north" {
		t.Fatalf("%+v", got)
	}

	ack, _ := json.Marshal(map[string]string{
		"tenantId": id.TenantID, "siteId": id.SiteID, "cameraId": id.CameraID,
		"localAlertId": rows[0].LocalAlertID, "state": "ack",
	})
	areq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/ack", bytes.NewReader(ack))
	areq.Header.Set("Authorization", "Bearer "+hq.DevAdmin)
	aresp, err := http.DefaultClient.Do(areq)
	if err != nil {
		t.Fatal(err)
	}
	abody, _ := io.ReadAll(aresp.Body)
	aresp.Body.Close()
	if aresp.StatusCode != http.StatusNoContent {
		t.Fatalf("%s %s", aresp.Status, abody)
	}
	if len(svc.Acks()) != 1 || svc.Acks()[0].State != "ack" {
		t.Fatalf("%+v", svc.Acks())
	}
}
