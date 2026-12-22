package cameras

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// monitoringBodyLayout stacks the camera table and the footer under it. The
// table is as tall as its rows need, so the footer follows the last camera; when
// there is not enough room for both, the table gets what is left and scrolls.
// It expects two objects: the table, then the footer.
type monitoringBodyLayout struct {
	tableHeight func() float32
}

func (l *monitoringBodyLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	table, footer := objects[0].MinSize(), objects[1].MinSize()
	return fyne.NewSize(fyne.Max(table.Width, footer.Width), table.Height+theme.Padding()+footer.Height)
}

func (l *monitoringBodyLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	table, footer := objects[0], objects[1]
	available := size.Height - theme.Padding() - footer.MinSize().Height
	height := fyne.Max(fyne.Min(l.tableHeight(), available), table.MinSize().Height)
	table.Move(fyne.NewPos(0, 0))
	table.Resize(fyne.NewSize(size.Width, height))
	top := height + theme.Padding()
	footer.Move(fyne.NewPos(0, top))
	footer.Resize(fyne.NewSize(size.Width, size.Height-top))
}

// tableRowsHeight is the height that shows all the rows of a table without
// scrolling, including room for the horizontal scroll bar under the last one.
func tableRowsHeight(rows int, rowHeight float32) float32 {
	return float32(rows)*(rowHeight+theme.Padding()) + theme.ScrollBarSize()
}
