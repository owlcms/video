package cameras

import (
	"crypto/sha1"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	camerascfg "github.com/owlcms/video/internal/config/cameras"
	"github.com/owlcms/video/internal/i18n"
)

// columnWidths are the widths of the columns of a table of sources. The header
// and every row use the same ones.
type columnWidths struct {
	enabled, shortID, copyURL, name, identity, url, port, format, transport, restart, probe, remove float32
}

func usbColumnWidths() columnWidths {
	widths := columnWidths{
		enabled: 100, shortID: 80, copyURL: 50, name: 260, identity: 220, port: 80, format: 110,
		restart: 80, probe: 80, remove: 80,
	}
	widths.fitTexts()
	return widths
}

func rtspColumnWidths() columnWidths {
	widths := columnWidths{
		enabled: 100, shortID: 90, copyURL: 50, name: 260, url: 350, port: 90, transport: 100,
		restart: 80, probe: 80, remove: 80,
	}
	// the check has its own text in this table
	widths.enabled = widthFor(widths.enabled, widget.NewCheck(i18n.T("Common.Enabled"), nil))
	widths.fitTexts()
	return widths
}

// fitTexts makes the columns wider when their texts need it: the initial widths
// are for English.
func (w *columnWidths) fitTexts() {
	w.enabled = widthFor(w.enabled, widget.NewLabel(i18n.T("Common.Enabled")))
	w.shortID = widthFor(w.shortID, widget.NewLabel(i18n.T("Cameras.ShortID")))
	w.port = widthFor(w.port, widget.NewLabel(i18n.T("Common.Port")))
	w.format = widthFor(w.format, widget.NewLabel(i18n.T("Cameras.Format")))
	w.transport = widthFor(w.transport, widget.NewLabel(i18n.T("Cameras.Transport")))
	w.restart = widthFor(w.restart, widget.NewButton(i18n.T("Common.Apply"), nil), widget.NewButton(i18n.T("Common.Add"), nil))
	w.probe = widthFor(w.probe, widget.NewButton(i18n.T("Cameras.Probe"), nil))
	w.remove = widthFor(w.remove, widget.NewButton(i18n.T("Common.Remove"), nil))
}

// widthFor returns the width that shows all the objects, or the minimum if it is
// larger.
func widthFor(minimum float32, objects ...fyne.CanvasObject) float32 {
	for _, object := range objects {
		minimum = fyne.Max(minimum, object.MinSize().Width)
	}
	return minimum
}

func fixedWidth(width float32, obj fyne.CanvasObject) fyne.CanvasObject {
	return container.NewGridWrap(fyne.NewSize(width, obj.MinSize().Height), obj)
}

func boolRef(v bool) *bool {
	value := v
	return &value
}

func newReadOnlyEntry(text string) *widget.Entry {
	entry := widget.NewEntry()
	entry.SetText(text)

	updating := false
	entry.OnChanged = func(value string) {
		if updating || value == text {
			return
		}
		updating = true
		entry.SetText(text)
		updating = false
	}

	return entry
}

func applyRestartButtonStyle(button *widget.Button, highlighted bool) {
	if button == nil {
		return
	}
	if highlighted {
		button.Importance = widget.DangerImportance
	} else {
		button.Importance = widget.MediumImportance
	}
	if button.Text == "" {
		button.SetText(i18n.T("Common.Apply"))
	}
	button.Refresh()
}

type usbSourceRow struct {
	attachmentPath  string
	matchKey        string
	identity        string
	detected        bool
	dirty           bool
	storedEnabled   bool
	storedName      string
	storedShortID   string
	storedPort      string
	storedFormat    string
	dirtyReasons    []string
	detectedPixFmt  string
	detectedSize    string
	detectedFPS     int
	detectedFormats []string
	monitoringOn    bool
	restartBtn      *widget.Button
	enabledCheck    *widget.Check
	nameEntry       *portTableEntry
	shortIDEntry    *portTableEntry
	portEntry       *portTableEntry
	formatSelect    *widget.Select
}

func newUSBSourceRow(spec sourceSpec) *usbSourceRow {
	enabledCheck := widget.NewCheck("", nil)
	enabledCheck.SetChecked(spec.Enabled)
	nameEntry := newPortTableEntry()
	// The same human-friendly name as the Monitoring tab; the identity column
	// keeps the full device identifier.
	nameEntry.SetText(monitoringCameraName(spec.Name))
	shortIDEntry := newPortTableEntry()
	shortIDEntry.SetText(spec.ShortID)
	portEntry := newPortTableEntry()
	if spec.OutputPort > 0 {
		portEntry.SetText(strconv.Itoa(spec.OutputPort))
	}
	formatOptions := append([]string{"Auto"}, spec.SupportedFormats...)
	formatSelect := widget.NewSelect(formatOptions, nil)
	if spec.PreferredFormat != "" {
		formatSelect.SetSelected(spec.PreferredFormat)
	} else {
		formatSelect.SetSelected("Auto")
	}
	r := &usbSourceRow{
		attachmentPath:  spec.AttachmentPath,
		matchKey:        spec.Key,
		identity:        spec.Summary,
		detected:        spec.Detected,
		dirtyReasons:    append([]string(nil), spec.DirtyReasons...),
		detectedPixFmt:  spec.Camera.PixFmt,
		detectedSize:    spec.Camera.Size,
		detectedFPS:     spec.Camera.Fps,
		detectedFormats: append([]string(nil), spec.SupportedFormats...),
		monitoringOn:    spec.MonitoringOn,
		enabledCheck:    enabledCheck,
		nameEntry:       nameEntry,
		shortIDEntry:    shortIDEntry,
		portEntry:       portEntry,
		formatSelect:    formatSelect,
	}
	if !r.detected {
		enabledCheck.Disable()
	}
	markDirty := func(_ string) { r.markDirty() }
	nameEntry.OnChanged = markDirty
	shortIDEntry.OnChanged = markDirty
	portEntry.OnChanged = markDirty
	r.markClean()
	return r
}

func (r *usbSourceRow) markDirty() {
	r.dirty = r.hasPendingChanges()
	r.refreshRestartHighlight()
}

func (r *usbSourceRow) markClean() {
	r.storedEnabled = r.enabledCheck.Checked
	r.storedName = strings.TrimSpace(r.nameEntry.Text)
	r.storedShortID = strings.TrimSpace(r.shortIDEntry.Text)
	r.storedPort = strings.TrimSpace(r.portEntry.Text)
	r.storedFormat = r.currentFormat()
	r.dirty = false
	r.refreshRestartHighlight()
}

func (r *usbSourceRow) refreshRestartHighlight() {
	applyRestartButtonStyle(r.restartBtn, r.hasPendingChanges() || hasDirtyReason(r.dirtyReasons, "restart"))
	if r.restartBtn != nil {
		r.restartBtn.Refresh()
	}
	if r.enabledCheck != nil {
		r.enabledCheck.Refresh()
	}
}

func (r *usbSourceRow) currentFormat() string {
	if r.formatSelect == nil {
		return "Auto"
	}
	selected := strings.TrimSpace(r.formatSelect.Selected)
	if selected == "" {
		return "Auto"
	}
	return selected
}

func (r *usbSourceRow) hasPendingChanges() bool {
	if r == nil {
		return false
	}
	return r.enabledCheck.Checked != r.storedEnabled ||
		strings.TrimSpace(r.nameEntry.Text) != r.storedName ||
		strings.TrimSpace(r.shortIDEntry.Text) != r.storedShortID ||
		strings.TrimSpace(r.portEntry.Text) != r.storedPort ||
		r.currentFormat() != r.storedFormat
}

// displayName is the name in the row, or the identity of the camera without one.
func (r *usbSourceRow) displayName() string {
	if name := strings.TrimSpace(r.nameEntry.Text); name != "" {
		return name
	}
	return r.identity
}

func (r *usbSourceRow) object(widths columnWidths, probe func(), _ func() bool, remove func(), restart func(), copyURL func(shortID string)) fyne.CanvasObject {
	r.nameEntry.onFocusLost = nil
	r.nameEntry.OnSubmitted = nil
	r.shortIDEntry.onFocusLost = nil
	r.shortIDEntry.OnSubmitted = nil
	r.portEntry.onFocusLost = nil
	r.portEntry.OnSubmitted = nil
	r.enabledCheck.OnChanged = func(_ bool) {
		r.markDirty()
	}
	r.formatSelect.OnChanged = func(_ string) {
		r.markDirty()
	}
	probeBtn := widget.NewButton(i18n.T("Cameras.Probe"), func() {
		if probe != nil {
			probe()
		}
	})
	restartBtn := widget.NewButton(i18n.T("Common.Apply"), func() {
		if restart != nil {
			restart()
		}
	})
	r.restartBtn = restartBtn
	r.refreshRestartHighlight()
	identity := newReadOnlyEntry(r.identity)
	removeControl := fyne.CanvasObject(widget.NewLabel(""))
	if !r.detected {
		removeControl = widget.NewButton(i18n.T("Common.Remove"), func() {
			if remove != nil {
				remove()
			}
		})
	}
	return container.NewHBox(
		fixedWidth(widths.enabled, r.enabledCheck),
		fixedWidth(widths.shortID, r.shortIDEntry),
		fixedWidth(widths.copyURL, widget.NewButtonWithIcon("", theme.ContentCopyIcon(), func() { copyURL(r.storedShortID) })),
		fixedWidth(widths.name, r.nameEntry),
		fixedWidth(widths.identity, identity),
		fixedWidth(widths.port, r.portEntry),
		fixedWidth(widths.format, r.formatSelect),
		fixedWidth(widths.restart, restartBtn),
		fixedWidth(widths.probe, probeBtn),
		fixedWidth(widths.remove, removeControl),
	)
}

// duplicateShortIDOwner returns the name of the other source that already uses
// the short ID, ignoring case. ownType and ownKey identify the source being
// edited, which is not compared with itself. A blank short ID never conflicts.
func duplicateShortIDOwner(shortID, ownType, ownKey string, sources ...[]sourceSpec) (string, bool) {
	shortID = strings.TrimSpace(shortID)
	if shortID == "" {
		return "", false
	}
	for _, group := range sources {
		for _, src := range group {
			if src.SourceType == ownType && src.Key == ownKey {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(src.ShortID), shortID) {
				return src.Name, true
			}
		}
	}
	return "", false
}

// claimShortID records that name uses the short ID, and fails if another source
// of the same save already does. It is the short ID counterpart of the output
// port check made when all sources are saved together.
func claimShortID(owners map[string]string, shortID, name string) error {
	shortID = strings.TrimSpace(shortID)
	if shortID == "" {
		return nil
	}
	key := strings.ToLower(shortID)
	if owner, exists := owners[key]; exists {
		return i18n.Error("Cameras.DuplicateShortID", shortID, owner, name)
	}
	owners[key] = name
	return nil
}

// checkEditedShortID refuses a changed short ID that is not made of letters,
// digits, '-' and '_'. An unchanged one is kept as it is, even if it does not
// follow the rule: existing IDs are reported, never rewritten.
func checkEditedShortID(entered, stored string) error {
	entered = strings.TrimSpace(entered)
	if entered == "" || entered == strings.TrimSpace(stored) || validShortID(entered) {
		return nil
	}
	return i18n.Error("Cameras.InvalidShortID", entered)
}

func (r *usbSourceRow) assignment() (camerascfg.DeviceAssignment, error) {
	if err := checkEditedShortID(r.shortIDEntry.Text, r.storedShortID); err != nil {
		return camerascfg.DeviceAssignment{}, err
	}
	port, err := parseOptionalPort(r.portEntry.Text)
	if err != nil {
		return camerascfg.DeviceAssignment{}, err
	}
	preferredFormat := ""
	if r.formatSelect.Selected != "Auto" && r.formatSelect.Selected != "" {
		preferredFormat = r.formatSelect.Selected
	}
	return camerascfg.DeviceAssignment{
		AttachmentPath:       r.attachmentPath,
		MatchKey:             r.matchKey,
		Name:                 strings.TrimSpace(r.nameEntry.Text),
		ShortID:              strings.TrimSpace(r.shortIDEntry.Text),
		OutputPort:           port,
		Disabled:             !r.enabledCheck.Checked,
		On:                   boolRef(r.monitoringOn),
		PreferredPixelFormat: preferredFormat,
		ProbePixelFormat:     strings.TrimSpace(r.detectedPixFmt),
		ProbeSize:            strings.TrimSpace(r.detectedSize),
		ProbeFPS:             r.detectedFPS,
		ProbeFormats:         append([]string(nil), r.detectedFormats...),
		DirtyReasons:         append([]string(nil), r.dirtyReasons...),
	}, nil
}

type rtspSourceRow struct {
	sourceID         string
	isAddRow         bool
	dirty            bool
	storedEnabled    bool
	storedName       string
	storedShortID    string
	storedURL        string
	storedPort       string
	storedTransport  string
	probeDirty       bool
	dirtyReasons     []string
	restartBtn       *widget.Button
	probeStatus      *widget.Label
	enabledCheck     *widget.Check
	enabledChanged   func(bool)
	nameEntry        *portTableEntry
	shortIDEntry     *portTableEntry
	urlEntry         *portTableEntry
	portEntry        *portTableEntry
	transportSelect  *widget.Select
	transportChanged func(string)
	detectedCodec    string
	detectedSize     string
	detectedFPS      int
	monitoringOn     bool
}

func newRTSPSourceRow(spec sourceSpec) *rtspSourceRow {
	enabledCheck := widget.NewCheck(i18n.T("Common.Enabled"), nil)
	enabledCheck.SetChecked(spec.Enabled)
	nameEntry := newPortTableEntry()
	nameEntry.SetText(spec.Name)
	shortIDEntry := newPortTableEntry()
	shortIDEntry.SetText(spec.ShortID)
	urlEntry := newPortTableEntry()
	urlEntry.SetText(spec.RTSP.RTSPURL)
	portEntry := newPortTableEntry()
	if spec.OutputPort > 0 {
		portEntry.SetText(strconv.Itoa(spec.OutputPort))
	}
	transportSelect := widget.NewSelect([]string{"tcp", "udp", "auto"}, nil)
	transport := strings.ToLower(strings.TrimSpace(spec.Transport))
	if transport == "" {
		transport = "auto"
	}
	transportSelect.SetSelected(transport)

	probeStatus := widget.NewLabel("")

	row := &rtspSourceRow{
		sourceID:        spec.Key,
		probeDirty:      spec.RTSP.ProbeDirty,
		dirtyReasons:    append([]string(nil), spec.DirtyReasons...),
		probeStatus:     probeStatus,
		enabledCheck:    enabledCheck,
		nameEntry:       nameEntry,
		shortIDEntry:    shortIDEntry,
		urlEntry:        urlEntry,
		portEntry:       portEntry,
		transportSelect: transportSelect,
		detectedCodec:   spec.RTSP.Codec,
		detectedSize:    spec.RTSP.ProbeSize,
		detectedFPS:     spec.RTSP.ProbeFPS,
		monitoringOn:    spec.MonitoringOn,
	}
	row.installAutoEnable()
	row.enabledChanged = row.enabledCheck.OnChanged
	row.transportChanged = row.transportSelect.OnChanged
	row.markClean()
	return row
}

func newBlankRTSPSourceRow() *rtspSourceRow {
	row := newRTSPSourceRow(sourceSpec{Enabled: false, Transport: "tcp"})
	row.isAddRow = true
	row.enabledCheck.SetChecked(false)
	return row
}

func (r *rtspSourceRow) object(widths columnWidths, add func(), _ func() bool, restart func(), probe func(), remove func(), copyURL func(shortID string)) fyne.CanvasObject {
	if r.isAddRow {
		addButton := widget.NewButton(i18n.T("Common.Add"), func() {
			if add != nil {
				add()
			}
		})
		return container.NewHBox(
			fixedWidth(widths.enabled, r.enabledCheck),
			fixedWidth(widths.shortID, r.shortIDEntry),
			fixedWidth(widths.copyURL, widget.NewLabel("")),
			fixedWidth(widths.name, r.nameEntry),
			fixedWidth(widths.url, r.urlEntry),
			fixedWidth(widths.port, r.portEntry),
			fixedWidth(widths.transport, r.transportSelect),
			fixedWidth(widths.restart, addButton),
			fixedWidth(widths.probe, widget.NewLabel("")),
			fixedWidth(widths.remove, widget.NewLabel("")),
		)
	}

	r.nameEntry.onFocusLost = nil
	r.nameEntry.OnSubmitted = nil
	r.shortIDEntry.onFocusLost = nil
	r.shortIDEntry.OnSubmitted = nil
	r.urlEntry.onFocusLost = nil
	r.urlEntry.OnSubmitted = nil
	r.portEntry.onFocusLost = nil
	r.portEntry.OnSubmitted = nil
	r.enabledCheck.OnChanged = func(value bool) {
		if r.enabledChanged != nil {
			r.enabledChanged(value)
		}
		r.markDirty()
	}
	r.transportSelect.OnChanged = func(value string) {
		if r.transportChanged != nil {
			r.transportChanged(value)
		}
		r.markDirty()
	}
	probeButton := widget.NewButton(i18n.T("Cameras.Probe"), func() {
		if probe != nil {
			probe()
		}
	})
	restartButton := widget.NewButton(i18n.T("Common.Apply"), func() {
		if restart != nil {
			restart()
		}
	})
	r.restartBtn = restartButton
	r.refreshRestartHighlight()
	removeButton := widget.NewButton(i18n.T("Common.Remove"), func() {
		if remove != nil {
			remove()
		}
	})
	return container.NewHBox(
		fixedWidth(widths.enabled, r.enabledCheck),
		fixedWidth(widths.shortID, r.shortIDEntry),
		fixedWidth(widths.copyURL, widget.NewButtonWithIcon("", theme.ContentCopyIcon(), func() { copyURL(r.storedShortID) })),
		fixedWidth(widths.name, r.nameEntry),
		fixedWidth(widths.url, r.urlEntry),
		fixedWidth(widths.port, r.portEntry),
		fixedWidth(widths.transport, r.transportSelect),
		fixedWidth(widths.restart, restartButton),
		fixedWidth(widths.probe, probeButton),
		fixedWidth(widths.remove, removeButton),
	)
}

func (r *rtspSourceRow) markDirty() {
	if r.isAddRow {
		return
	}
	r.dirty = r.hasPendingChanges()
	r.refreshRestartHighlight()
}

func (r *rtspSourceRow) markClean() {
	r.storedEnabled = r.enabledCheck.Checked
	r.storedName = strings.TrimSpace(r.nameEntry.Text)
	r.storedShortID = strings.TrimSpace(r.shortIDEntry.Text)
	r.storedURL = strings.TrimSpace(r.urlEntry.Text)
	r.storedPort = strings.TrimSpace(r.portEntry.Text)
	r.storedTransport = r.currentTransport()
	r.dirty = false
	r.refreshRestartHighlight()
}

func (r *rtspSourceRow) refreshRestartHighlight() {
	applyRestartButtonStyle(r.restartBtn, r.hasPendingChanges() || hasDirtyReason(r.dirtyReasons, "restart"))
	if r.restartBtn != nil {
		r.restartBtn.Refresh()
	}
	if r.enabledCheck != nil {
		r.enabledCheck.Refresh()
	}
}

func (r *rtspSourceRow) currentTransport() string {
	if r.transportSelect == nil {
		return "tcp"
	}
	transport := strings.ToLower(strings.TrimSpace(r.transportSelect.Selected))
	if transport == "" {
		return "tcp"
	}
	return transport
}

func (r *rtspSourceRow) hasPendingChanges() bool {
	if r == nil || r.isAddRow {
		return false
	}
	return r.enabledCheck.Checked != r.storedEnabled ||
		strings.TrimSpace(r.nameEntry.Text) != r.storedName ||
		strings.TrimSpace(r.shortIDEntry.Text) != r.storedShortID ||
		strings.TrimSpace(r.urlEntry.Text) != r.storedURL ||
		strings.TrimSpace(r.portEntry.Text) != r.storedPort ||
		r.currentTransport() != r.storedTransport
}

func (r *rtspSourceRow) installAutoEnable() {
	autoEnable := func(_ string) {
		if !r.hasContent() {
			return
		}
		if !r.enabledCheck.Checked {
			r.enabledCheck.SetChecked(true)
		}
		r.markDirty()
	}
	r.nameEntry.OnChanged = autoEnable
	r.shortIDEntry.OnChanged = autoEnable
	r.urlEntry.OnChanged = func(value string) {
		autoEnable(value)
		if strings.TrimSpace(value) != "" {
			r.probeDirty = true
			r.dirtyReasons = addReason(r.dirtyReasons, "probe")
		}
	}
	r.portEntry.OnChanged = autoEnable
	r.transportSelect.OnChanged = func(_ string) {
		r.markDirty()
		if !r.isAddRow {
			r.probeDirty = true
			r.dirtyReasons = addReason(r.dirtyReasons, "probe")
		}
	}
	r.enabledCheck.OnChanged = func(_ bool) { r.markDirty() }
}

func (r *rtspSourceRow) hasContent() bool {
	return strings.TrimSpace(r.nameEntry.Text) != "" ||
		strings.TrimSpace(r.shortIDEntry.Text) != "" ||
		strings.TrimSpace(r.urlEntry.Text) != "" ||
		strings.TrimSpace(r.portEntry.Text) != ""
}

func (r *rtspSourceRow) source() (camerascfg.RTSPSource, bool, error) {
	urlValue := strings.TrimSpace(r.urlEntry.Text)
	nameValue := strings.TrimSpace(r.nameEntry.Text)
	if urlValue == "" && nameValue == "" {
		return camerascfg.RTSPSource{}, true, nil
	}
	if urlValue == "" {
		return camerascfg.RTSPSource{}, false, i18n.Error("Cameras.URLRequired")
	}
	if err := checkEditedShortID(r.shortIDEntry.Text, r.storedShortID); err != nil {
		return camerascfg.RTSPSource{}, false, err
	}
	port, err := parseOptionalPort(r.portEntry.Text)
	if err != nil {
		return camerascfg.RTSPSource{}, false, err
	}
	transport := strings.ToLower(strings.TrimSpace(r.transportSelect.Selected))
	if transport == "" {
		transport = "tcp"
	}
	sourceID := strings.TrimSpace(r.sourceID)
	if sourceID == "" {
		sourceID = tempRTSPSourceID(urlValue)
	}
	probeDirty := r.probeDirty
	if strings.TrimSpace(r.detectedCodec) == "" {
		probeDirty = true
	}
	dirtyReasons := append([]string(nil), r.dirtyReasons...)
	if probeDirty {
		dirtyReasons = addReason(dirtyReasons, "probe")
	} else {
		dirtyReasons = removeReason(dirtyReasons, "probe")
	}
	return camerascfg.RTSPSource{
		SourceID:     sourceID,
		Name:         nameValue,
		ShortID:      strings.TrimSpace(r.shortIDEntry.Text),
		Enabled:      r.enabledCheck.Checked,
		On:           boolRef(r.monitoringOn),
		RTSPURL:      urlValue,
		OutputPort:   port,
		Transport:    transport,
		Codec:        r.detectedCodec,
		ProbeSize:    r.detectedSize,
		ProbeFPS:     r.detectedFPS,
		ProbeDirty:   probeDirty,
		DirtyReasons: dirtyReasons,
	}, false, nil
}

func addReason(reasons []string, reason string) []string {
	reason = strings.ToLower(strings.TrimSpace(reason))
	if reason == "" {
		return append([]string(nil), reasons...)
	}
	for _, existing := range reasons {
		if strings.ToLower(strings.TrimSpace(existing)) == reason {
			return append([]string(nil), reasons...)
		}
	}
	updated := append([]string(nil), reasons...)
	updated = append(updated, reason)
	return updated
}

func removeReason(reasons []string, reason string) []string {
	reason = strings.ToLower(strings.TrimSpace(reason))
	if reason == "" {
		return append([]string(nil), reasons...)
	}
	updated := make([]string, 0, len(reasons))
	for _, existing := range reasons {
		if strings.ToLower(strings.TrimSpace(existing)) == reason {
			continue
		}
		updated = append(updated, existing)
	}
	return updated
}

func tempRTSPSourceID(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err == nil {
		parsed.User = nil
		parsed.RawQuery = ""
		parsed.Fragment = ""
		raw = parsed.String()
	}
	hash := sha1.Sum([]byte(strings.TrimSpace(raw)))
	return "rtsp-" + hex.EncodeToString(hash[:])[:10]
}

func parseOptionalPort(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, i18n.Error("Cameras.InvalidPort", raw)
	}
	return port, nil
}

func removeDeviceAssignment(assignments []camerascfg.DeviceAssignment, attachmentPath, matchKey string) ([]camerascfg.DeviceAssignment, camerascfg.DeviceAssignment, bool) {
	attachmentPath = strings.TrimSpace(attachmentPath)
	matchKey = strings.TrimSpace(matchKey)
	for i := range assignments {
		if attachmentPath != "" && strings.TrimSpace(assignments[i].AttachmentPath) == attachmentPath {
			removed := assignments[i]
			updated := append([]camerascfg.DeviceAssignment{}, assignments[:i]...)
			updated = append(updated, assignments[i+1:]...)
			return updated, removed, true
		}
		if matchKey != "" && strings.TrimSpace(assignments[i].MatchKey) == matchKey {
			removed := assignments[i]
			updated := append([]camerascfg.DeviceAssignment{}, assignments[:i]...)
			updated = append(updated, assignments[i+1:]...)
			return updated, removed, true
		}
	}
	return assignments, camerascfg.DeviceAssignment{}, false
}
