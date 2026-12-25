//go:build windows

package winui

import "testing"

func TestEnablePerMonitorDPIV2AndScaling(t *testing.T) {
	EnablePerMonitorDPIV2()
	dpi := GetSystemDPI()
	w, h := ScaleForDPI(1100, 740)
	t.Logf("Detected system DPI=%d (%.0f%%), scaled window=%dx%d", dpi, float64(dpi)*100.0/96.0, w, h)
	if dpi < 96 {
		t.Fatalf("unexpected DPI: %d", dpi)
	}
	if w < 600 || h < 400 {
		t.Fatalf("unexpected scaled dimensions: %dx%d", w, h)
	}
}
