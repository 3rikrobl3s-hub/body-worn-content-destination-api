package camera

import "github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"

// Limits is the bandwidth snapshot the governor reads.
type Limits struct {
	MaxClipUploads int
	Saturated      bool
	ClipInFlight   int
}

// Admission is what the camera may start right now.
// A delayed clip is kept queued. It is not dropped.
type Admission struct {
	Alert     bool
	Mosaic    bool
	Detail    bool
	ClipNow   bool
	ClipDelay bool
}

// Admit applies the site policy. Alerts and mosaic are always admitted.
// Saturation sheds detail first, then holds clip uploads.
func Admit(l Limits) Admission {
	max := l.MaxClipUploads
	if max <= 0 {
		max = protocol.MaxClipUploads
	}
	a := Admission{Alert: true, Mosaic: true}
	if l.Saturated {
		a.ClipDelay = true
		return a
	}
	a.Detail = l.ClipInFlight == 0
	if l.ClipInFlight >= max {
		a.ClipDelay = true
		return a
	}
	a.ClipNow = true
	return a
}
