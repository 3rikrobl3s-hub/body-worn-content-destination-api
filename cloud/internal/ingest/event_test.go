package ingest

import "testing"

func TestValidateCompleteRecording(t *testing.T) {
	ev := CompleteRecordingEvent{
		Event:       "recording.complete",
		TenantID:    "not-a-uuid",
		ContainerID: "user_device_20240101T000000Z",
		Device:      "device",
	}
	if err := ev.Validate(); err == nil {
		t.Fatal("expected invalid tenant")
	}
	ev.TenantID = "11111111-1111-1111-1111-111111111111"
	if err := ev.Validate(); err != nil {
		t.Fatal(err)
	}
	ev.Event = "object.put"
	if err := ev.Validate(); err == nil {
		t.Fatal("object PUT events must be rejected")
	}
}

func TestValidateRequiresContainer(t *testing.T) {
	ev := CompleteRecordingEvent{
		TenantID: "11111111-1111-1111-1111-111111111111",
		Device:   "serial",
	}
	if err := ev.Validate(); err == nil {
		t.Fatal("container_id required")
	}
}

func TestNormalizedObjectsInferKind(t *testing.T) {
	ev := CompleteRecordingEvent{
		TenantID:    "11111111-1111-1111-1111-111111111111",
		ContainerID: "u_d_t",
		Objects: []ObjectRef{
			{Key: "tenants/t/rec/clip.mkv", Checksum: "abc"},
			{Key: "tenants/t/rec/complete"},
			{Key: "tenants/t/rec/bookmark_1"},
		},
	}
	got := ev.NormalizedObjects()
	if got[0].Kind != "clip" || got[1].Kind != "complete" || got[2].Kind != "bookmark" {
		t.Fatalf("%+v", got)
	}
}

func TestDeviceSerialFromContainer(t *testing.T) {
	ev := CompleteRecordingEvent{ContainerID: "userid_BWCSERIAL_20240101T000000Z"}
	if ev.DeviceSerial() != "BWCSERIAL" {
		t.Fatalf("got %q", ev.DeviceSerial())
	}
}
