package replays

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/owlcms/video/internal/access"
	"github.com/owlcms/video/internal/camerabridge"
	replayscfg "github.com/owlcms/video/internal/config/replays"
	"github.com/owlcms/video/internal/i18n"
	"github.com/owlcms/video/internal/iputils"
	"github.com/owlcms/video/internal/logging"
)

var refreshAccessDialog func()

func accessStatusText(service *access.Service) string {
	state, viewers := service.ViewerState()
	if state == access.StateUnavailable {
		return i18n.T("Access.Status.Unreadable")
	}
	if state == access.StateOpen {
		return i18n.T("Access.Status.Open")
	}
	count := 0
	var next time.Time
	for _, viewer := range viewers {
		if time.Now().Before(viewer.ExpiresAt) {
			count++
			if next.IsZero() || viewer.ExpiresAt.Before(next) {
				next = viewer.ExpiresAt
			}
		}
	}
	if count == 0 {
		return i18n.T("Access.Status.NoneValid")
	}
	return i18n.T("Access.Status.Valid",
		count, next.Local().Format(time.DateTime))
}

// accessErrorText is the text shown for an error of the access service. The
// errors that are not caused by what the user entered are shown as they are.
func accessErrorText(err error) string {
	switch {
	case errors.Is(err, access.ErrInvalidTokenName):
		return i18n.T("Access.Error.InvalidName")
	case errors.Is(err, access.ErrTooManyTokens):
		return i18n.T("Access.Error.TooMany", access.MaxTokens)
	case errors.Is(err, access.ErrTokenNameExists):
		return i18n.T("Access.Error.NameExists")
	case errors.Is(err, access.ErrTokenNotFound):
		return i18n.T("Access.Error.NotFound")
	case errors.Is(err, access.ErrTokenNotKept):
		return i18n.T("Access.Error.NotKept")
	}
	return err.Error()
}

func showAccessDialog(window fyne.Window, cfg *replayscfg.Config, service *access.Service) {
	name := widget.NewEntry()
	name.SetPlaceHolder(i18n.T("Access.NewName"))
	rows := container.NewVBox()
	status := widget.NewLabel("")
	errorLabel := widget.NewLabel("")
	// note says what was done; it never shows a token.
	note := widget.NewLabel("")
	var busy bool
	var refresh func()
	var content *fyne.Container
	var scroll *container.Scroll

	run := func(action func() (string, access.Viewer, error)) {
		if busy {
			return
		}
		busy = true
		refresh()
		go func() {
			token, viewer, err := action()
			fyne.Do(func() {
				busy = false
				if err != nil {
					errorLabel.SetText(accessErrorText(err))
				} else {
					errorLabel.SetText("")
					if token != "" {
						name.SetText("")
						note.SetText(i18n.T("Access.Ready", viewer.Name))
					}
				}
				refresh()
			})
		}()
	}

	var addToken func()
	add := widget.NewButton(i18n.T("Access.Add"), func() { addToken() })
	addToken = func() {
		tokenName := name.Text
		confirm := func(ok bool) {
			if ok {
				run(func() (string, access.Viewer, error) {
					value, viewer, err := service.AddViewer(tokenName)
					if err == nil {
						logging.InfoLogger.Printf("Replays access token %q added, expires %s", viewer.Name, viewer.ExpiresAt)
					}
					return value, viewer, err
				})
			}
		}
		state, _ := service.ViewerState()
		switch state {
		case access.StateOpen:
			dialog.ShowConfirm(i18n.T("Access.Enable.Title"),
				i18n.T("Access.Enable.Message"), confirm, window)
		case access.StateUnavailable:
			dialog.ShowConfirm(i18n.T("Access.Replace.Title"),
				i18n.T("Access.Replace.Message"), confirm, window)
		default:
			confirm(true)
		}
	}
	name.OnSubmitted = func(string) { addToken() }
	refresh = func() {
		_, viewers := service.ViewerState()
		status.SetText(accessStatusText(service))
		rows.RemoveAll()
		for _, v := range viewers {
			viewer := v
			expiry := viewer.ExpiresAt.Local().Format(time.DateTime)
			if !time.Now().Before(viewer.ExpiresAt) {
				expiry = i18n.T("Access.Expired") + " " + expiry
			}
			label := widget.NewLabel(fmt.Sprintf("%s | %s", viewer.Name, expiry))
			regenerate := widget.NewButton(i18n.T("Access.Regenerate"), func() {
				dialog.ShowConfirm(i18n.T("Access.Regenerate.Title"),
					i18n.T("Access.Regenerate.Message", viewer.Name),
					func(ok bool) {
						if ok {
							run(func() (string, access.Viewer, error) {
								value, updated, err := service.RegenerateViewer(viewer.ID)
								if err == nil {
									logging.InfoLogger.Printf("Replays access token %q regenerated, expires %s", updated.Name, updated.ExpiresAt)
								}
								return value, updated, err
							})
						}
					}, window)
			})
			revoke := widget.NewButton(i18n.T("Access.Revoke"), func() {
				message := i18n.T("Access.Revoke.Message", viewer.Name)
				if len(viewers) == 1 {
					message += "\n" + i18n.T("Access.Revoke.Last")
				}
				dialog.ShowConfirm(i18n.T("Access.Revoke.Title"), message, func(ok bool) {
					if ok {
						run(func() (string, access.Viewer, error) {
							err := service.RevokeViewer(viewer.ID)
							if err == nil {
								logging.InfoLogger.Printf("Replays access token %q revoked", viewer.Name)
							}
							return "", access.Viewer{}, err
						})
					}
				}, window)
			})
			actions := container.NewHBox()
			if service.ViewerTokenKept(viewer.ID) {
				for _, link := range tokenLinkKinds(cfg) {
					link := link
					actions.Add(widget.NewButtonWithIcon(link.label, theme.ContentCopyIcon(), func() {
						copyTokenLink(window, cfg, service, viewer, link, note)
					}))
				}
			} else {
				actions.Add(widget.NewLabel(i18n.T("Access.RegenerateToCopy")))
			}
			actions.Add(regenerate)
			actions.Add(revoke)
			if busy {
				regenerate.Disable()
				revoke.Disable()
			}
			rows.Add(container.NewHBox(tokenNameColumn(label), actions))
		}
		// The row for the next token always ends the list: its name, in the
		// column of the names above, then Add.
		rows.Add(container.NewHBox(tokenNameColumn(name), add))
		if busy {
			add.Disable()
		} else {
			add.Enable()
		}
		// Adding rows only lays out the rows box within its previous size;
		// the enclosing box and scroll must be laid out again.
		if scroll != nil {
			content.Refresh()
			content.Resize(content.MinSize().Max(scroll.Size()))
			scroll.Refresh()
		}
	}
	refreshAccessDialog = refresh
	refresh()
	content = container.NewVBox(status, rows, note, errorLabel)
	scroll = container.NewVScroll(content)
	d := dialog.NewCustom(i18n.T("Access.Title"), i18n.T("Common.Close"), scroll, window)
	d.Resize(fyne.NewSize(1000, 420))
	d.SetOnClosed(func() { refreshAccessDialog = nil })
	d.Show()
}

// tokenNameWidth is the width of the name column of the token list, shared by
// the existing tokens and the box for the next one.
const tokenNameWidth = 300

func tokenNameColumn(object fyne.CanvasObject) fyne.CanvasObject {
	return container.NewGridWrap(fyne.NewSize(tokenNameWidth, object.MinSize().Height), object)
}

// tokenLinkKind is one of the things a token row can copy.
type tokenLinkKind struct {
	label string
	// build returns what is copied, from the token and the addresses.
	build func(token, lan, public string) string
	// what names it in the note shown after copying.
	what string
}

// tokenLinkKinds are the copy buttons of a token row: the token itself (for the
// Tracker plugins), the replays page for a browser or a Tracker page, the
// latest replay of camera 1 for an OBS media source, and the public sign-in
// address when there is one.
func tokenLinkKinds(cfg *replayscfg.Config) []tokenLinkKind {
	q := func(token string) string { return url.Values{"token": []string{token}}.Encode() }
	kinds := []tokenLinkKind{
		{i18n.T("Access.Copy.Token"), func(token, _, _ string) string { return token }, i18n.T("Access.Copied.Token")},
		{i18n.T("Access.Copy.Replays"), func(token, lan, _ string) string { return lan + "/?" + q(token) }, i18n.T("Access.Copied.Replays")},
		{"OBS", func(token, lan, _ string) string { return lan + "/replay/1?" + q(token) }, i18n.T("Access.Copied.OBS")},
	}
	if cfg.PublicURL != "" {
		kinds = append(kinds, tokenLinkKind{i18n.T("Access.Copy.Public"), func(token, _, public string) string { return public + "/?" + q(token) }, i18n.T("Access.Copied.Public")})
	}
	for _, shortID := range cameraShortIDs() {
		shortID := shortID
		kinds = append(kinds, tokenLinkKind{shortID, func(token, lan, _ string) string {
			return lan + camerabridge.PagePath(shortID) + "?" + q(token)
		}, i18n.T("Access.Copied.Camera", shortID)})
	}
	return kinds
}

// cameraShortIDs lists the cameras served to browsers, for the camera buttons of
// the token rows. The host sets it; it lists nothing while cameras are not served.
var cameraShortIDs = func() []string { return nil }

// SetCameraLinks tells the token dialog which cameras have a browser address.
func SetCameraLinks(shortIDs func() []string) {
	cameraShortIDs = shortIDs
}

// copyTokenLink copies one link of a token. Reading the token decrypts it with
// a key read from disk, so it is done off the UI thread.
func copyTokenLink(window fyne.Window, cfg *replayscfg.Config, service *access.Service, viewer access.Viewer, kind tokenLinkKind, note *widget.Label) {
	lan := "http://" + net.JoinHostPort(iputils.PreferredHost(), fmt.Sprint(cfg.Port))
	public := cfg.PublicURL
	go func() {
		token, err := service.ViewerToken(viewer.ID)
		fyne.Do(func() {
			if err != nil {
				note.SetText(accessErrorText(err))
				return
			}
			window.Clipboard().SetContent(kind.build(token, lan, public))
			note.SetText(i18n.T("Access.Copied", kind.what, viewer.Name))
		})
	}()
}

// accessDelinquent reports that tokens exist but none is valid: nobody can view
// the replays until one is regenerated or access is opened.
func accessDelinquent(service *access.Service) bool {
	state, viewers := service.ViewerState()
	if state != access.StateProtected {
		return false
	}
	for _, viewer := range viewers {
		if time.Now().Before(viewer.ExpiresAt) {
			return false
		}
	}
	return true
}

// newAccessRow is the row for who can use Video: a checkbox that makes the
// replays and the cameras need an access token (or opens them again), and the
// button that manages the tokens. The Monitoring tab and the Configuration tab show
// one each; both follow every change.
func newAccessRow(window fyne.Window, cfg *replayscfg.Config, service *access.Service) fyne.CanvasObject {
	status := widget.NewLabel("")
	manage := widget.NewButton(i18n.T("Access.Menu"), func() { showAccessDialog(window, cfg, service) })
	updating := false
	var require *widget.Check
	var refresh func()

	require = widget.NewCheck(i18n.T("Access.Require"), func(wanted bool) {
		if updating {
			return
		}
		if wanted {
			// Access only starts needing a token when the first one exists: it
			// is named and added in the list. Until then the box stays unticked.
			showAccessDialog(window, cfg, service)
			refresh()
			return
		}
		dialog.ShowConfirm(i18n.T("Access.Open.Title"),
			i18n.T("Access.Open.Message"), func(ok bool) {
				if !ok {
					refresh()
					return
				}
				go func() {
					err := service.OpenViewerAccess()
					fyne.Do(func() {
						if err != nil {
							dialog.ShowError(err, window)
						} else {
							logging.InfoLogger.Print("Video access opened, all tokens deleted")
						}
						refresh()
					})
				}()
			}, window)
	})

	refresh = func() {
		state, _ := service.ViewerState()
		status.SetText(accessStatusText(service))
		updating = true
		require.SetChecked(state != access.StateOpen)
		updating = false
		if state == access.StateUnavailable {
			// Repairing an unreadable file is done in the token dialog.
			require.Disable()
		} else {
			require.Enable()
		}
		if accessDelinquent(service) || state == access.StateUnavailable {
			manage.Importance = widget.DangerImportance
		} else {
			manage.Importance = widget.MediumImportance
		}
		manage.Refresh()
	}
	refresh()
	service.OnChange(func() { fyne.Do(refresh) })
	return container.NewHBox(require, manage, status)
}

// NewAccessRow makes another access row, for the Configuration tab of the
// cameras.
func (u *UI) NewAccessRow() fyne.CanvasObject {
	if u.window == nil || viewerAccess == nil {
		return widget.NewLabel("")
	}
	return newAccessRow(u.window, u.cfg, viewerAccess)
}
