package replays

import (
	"fmt"
	"net"
	"net/url"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/owlcms/video/internal/access"
	"github.com/owlcms/video/internal/camerabridge"
	replayscfg "github.com/owlcms/video/internal/config/replays"
	"github.com/owlcms/video/internal/iputils"
	"github.com/owlcms/video/internal/logging"
)

var refreshAccessDialog func()

func accessStatusText(service *access.Service) string {
	state, viewers := service.ViewerState()
	if state == access.StateUnavailable {
		return lang.Localize("Access: token file unreadable - all viewers refused")
	}
	if state == access.StateOpen {
		return lang.Localize("Access: open (no token)")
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
		return lang.Localize("Access: token required - no valid token, all viewers refused")
	}
	return fmt.Sprintf(lang.Localize("Access: token required - %d valid, next expiry %s"),
		count, next.Local().Format(time.DateTime))
}

func showAccessDialog(window fyne.Window, cfg *replayscfg.Config, service *access.Service) {
	name := widget.NewEntry()
	name.SetPlaceHolder(lang.Localize("New token name"))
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
					errorLabel.SetText(lang.Localize(err.Error()))
				} else {
					errorLabel.SetText("")
					if token != "" {
						name.SetText("")
						note.SetText(fmt.Sprintf(lang.Localize("%s is ready: use its copy buttons to hand out the token or its links."), viewer.Name))
					}
				}
				refresh()
			})
		}()
	}

	var addToken func()
	add := widget.NewButton(lang.Localize("Add"), func() { addToken() })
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
			dialog.ShowConfirm(lang.Localize("Enable token access"),
				lang.Localize("Viewers without a token, including OBS and Tracker, will be refused, for the replays and the cameras."), confirm, window)
		case access.StateUnavailable:
			dialog.ShowConfirm(lang.Localize("Replace unreadable access file"),
				lang.Localize("The unreadable access file will be replaced and existing tokens will be lost."), confirm, window)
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
				expiry = lang.Localize("EXPIRED") + " " + expiry
			}
			label := widget.NewLabel(fmt.Sprintf("%s | %s", viewer.Name, expiry))
			regenerate := widget.NewButton(lang.Localize("Regenerate"), func() {
				dialog.ShowConfirm(lang.Localize("Regenerate token"),
					fmt.Sprintf(lang.Localize("%s's current token and browser sessions will stop working."), viewer.Name),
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
			revoke := widget.NewButton(lang.Localize("Revoke"), func() {
				message := fmt.Sprintf(lang.Localize("Revoke %s's token?"), viewer.Name)
				if len(viewers) == 1 {
					message += "\n" + lang.Localize("This is the last token. The replays and the cameras will become accessible without a token.")
				}
				dialog.ShowConfirm(lang.Localize("Revoke token"), message, func(ok bool) {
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
				actions.Add(widget.NewLabel(lang.Localize("regenerate to copy")))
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
	d := dialog.NewCustom(lang.Localize("Video access tokens"), lang.Localize("Close"), scroll, window)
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
		{lang.Localize("Token"), func(token, _, _ string) string { return token }, lang.Localize("token")},
		{lang.Localize("Replays"), func(token, lan, _ string) string { return lan + "/?" + q(token) }, lang.Localize("replays address")},
		{lang.Localize("OBS"), func(token, lan, _ string) string { return lan + "/replay/1?" + q(token) }, lang.Localize("OBS address")},
	}
	if cfg.PublicURL != "" {
		kinds = append(kinds, tokenLinkKind{lang.Localize("Public"), func(token, _, public string) string { return public + "/?" + q(token) }, lang.Localize("public sign-in address")})
	}
	for _, shortID := range cameraShortIDs() {
		shortID := shortID
		kinds = append(kinds, tokenLinkKind{shortID, func(token, lan, _ string) string {
			return lan + camerabridge.PagePath(shortID) + "?" + q(token)
		}, fmt.Sprintf(lang.Localize("camera %s address"), shortID)})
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
				note.SetText(lang.Localize(err.Error()))
				return
			}
			window.Clipboard().SetContent(kind.build(token, lan, public))
			note.SetText(fmt.Sprintf(lang.Localize("Copied the %s of %s."), kind.what, viewer.Name))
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
	manage := widget.NewButton(lang.Localize("Access Tokens..."), func() { showAccessDialog(window, cfg, service) })
	updating := false
	var require *widget.Check
	var refresh func()

	require = widget.NewCheck(lang.Localize("Require an access token"), func(wanted bool) {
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
		dialog.ShowConfirm(lang.Localize("Open access"),
			lang.Localize("All tokens will be deleted. Anyone who can reach the server can view the replays and the cameras."), func(ok bool) {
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
