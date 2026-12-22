package cameras

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

func TestMonitoringBodyLayoutFitsTableToRows(t *testing.T) {
	test.NewTempApp(t)
	table := canvas.NewRectangle(nil)
	footer := canvas.NewRectangle(nil)
	footer.SetMinSize(fyne.NewSize(10, 100))
	wanted := float32(150)
	layout := &monitoringBodyLayout{tableHeight: func() float32 { return wanted }}
	objects := []fyne.CanvasObject{table, footer}

	layout.Layout(objects, fyne.NewSize(500, 600))
	if got := table.Size().Height; got != 150 {
		t.Fatalf("table height = %v, want 150", got)
	}
	if got, want := footer.Position().Y, 150+theme.Padding(); got != want {
		t.Fatalf("footer top = %v, want %v", got, want)
	}

	wanted = 900
	layout.Layout(objects, fyne.NewSize(500, 600))
	if got, want := table.Size().Height, 500-theme.Padding(); got != want {
		t.Fatalf("table height with too many rows = %v, want %v", got, want)
	}
}
