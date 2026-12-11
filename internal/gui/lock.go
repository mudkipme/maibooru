package gui

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/settings"
	"github.com/mudkipme/maibooru/internal/touchid"
)

const (
	minPINLength  = 4
	pinIterations = 100_000
)

// lockState is the lock over the window, asking for the PIN or Touch ID.
type lockState struct {
	locked  *ui.Signal[bool]
	pin     *ui.Signal[string]
	err     *ui.Signal[string]
	touchID bool             // Touch ID may unlock this time
	asked   bool             // Touch ID was asked for since the lock
	busy    *ui.Signal[bool] // Touch ID is asking
	cancel  context.CancelFunc
}

func newLockState() lockState {
	return lockState{locked: ui.NewSignal(false), pin: ui.NewSignal(""), err: ui.NewSignal(""), busy: ui.NewSignal(false)}
}

// reset locks or unlocks, forgetting what was typed.
func (lk *lockState) reset(locked, touchID bool) {
	if lk.cancel != nil {
		lk.cancel()
		lk.cancel = nil
	}
	lk.touchID, lk.asked = touchID, false
	lk.pin.Set("")
	lk.err.Set("")
	lk.busy.Set(false)
	lk.locked.Set(locked)
}

// pinSetup is the dialog choosing a PIN.
type pinSetup struct {
	open       *ui.Signal[bool]
	pin, again *ui.Signal[string]
}

func newPinSetup() pinSetup {
	return pinSetup{open: ui.NewSignal(false), pin: ui.NewSignal(""), again: ui.NewSignal("")}
}

func (d *pinSetup) show() {
	d.pin.Set("")
	d.again.Set("")
	d.open.Set(true)
}

// Lock locks the window, when the user chose a PIN.
func (a *App) Lock() {
	if a.cfg.Peek().PINHash == "" || a.lock.locked.Peek() {
		return
	}
	a.lock.reset(true, a.touchIDReady())
	a.viewer.suspend()
}

// tryPIN unlocks the app with the PIN typed.
func (a *App) tryPIN() {
	if checkPIN(a.cfg.Peek().PINHash, a.lock.pin.Peek()) {
		a.unlock()
		return
	}
	a.lock.pin.Set("")
	a.lock.err.Set("Wrong PIN.")
}

func (a *App) unlock() {
	a.lock.reset(false, false)
	a.viewer.resume(a)
	a.flushWaiting()
}

// touchIDReady reports whether Touch ID may unlock the app now.
func (a *App) touchIDReady() bool {
	return a.cfg.Peek().TouchID && a.opts.TouchID != nil && a.opts.TouchID.Available()
}

func (a *App) askTouchID() {
	lk := &a.lock
	ctx, cancel := context.WithCancel(context.Background())
	lk.cancel = cancel
	lk.busy.Set(true)
	lk.err.Set("")
	go func() {
		err := a.opts.TouchID.Authenticate(ctx, "unlock your library")
		a.post(func() {
			cancel()
			if !lk.locked.Peek() {
				return
			}
			lk.busy.Set(false)
			lk.cancel = nil
			switch {
			case err == nil:
				a.unlock()
			case errors.Is(err, touchid.ErrCanceled), errors.Is(err, context.Canceled):
			case errors.Is(err, touchid.ErrFailed):
				lk.err.Set("Touch ID didn't recognize you.")
			default:
				lk.err.Set(err.Error())
			}
		})
	}()
}

// digitsOnly keeps a PIN typed to its digits.
func digitsOnly(pin *ui.Signal[string]) {
	ui.Watch(pin.Get, func(v, _ string) {
		if d := digits(v); d != v {
			pin.Set(d)
		}
	})
}

func (a *App) lockView() {
	lk := &a.lock
	active := ui.Current().WindowActive()
	ui.Watch(active.Get, func(on, _ bool) {
		if on && lk.touchID && !lk.asked {
			lk.asked = true
			a.askTouchID()
		}
	})
	digitsOnly(lk.pin)
	ui.Watch(lk.pin.Get, func(string, string) { lk.err.Set("") })
	bar := ui.Current().TitleBar()
	ok := func() bool { return len(lk.pin.Get()) >= minPINLength }
	unlock := func() {
		if ui.Untrack(ok) {
			a.tryPIN()
		}
	}
	ui.Column().Style(fill).Children(func() {
		ui.Box().DragWindow().Style(noShrink, s.Height(func() float32 { return max(bar.Get().Height, 0) }))
		ui.Column().Style(grow, centered).Children(func() {
			ui.Column().Style(s.Width(280), s.Gap(14), s.Align(s.Center)).Children(func() {
				ui.Icon(iconLock).Style(s.FontSize(40), s.TextColor(s.Palette.Accent))
				ui.Text("Maibooru is locked").Style(s.FontSize(20), bold)
				ui.TextInput(lk.pin).Placeholder("PIN").Password(true).OnSubmit(unlock).Label("PIN").AutoFocus().Style(s.Width(s.Fill))
				ui.PrimaryButton("Unlock").Disabled(func() bool { return !ok() }).OnClick(unlock).Style(s.Width(s.Fill))
				if lk.touchID {
					ui.Button("Use Touch ID").Disabled(lk.busy.Get).OnClick(a.askTouchID).Style(s.Width(s.Fill))
				}
				ui.Show(func() bool { return lk.err.Get() != "" }, func() {
					ui.Text(lk.err.Get).Style(small, s.TextColor(s.Palette.Danger))
				})
			})
		})
	})
}

// lockSettings is the section of the settings choosing the PIN.
func (a *App) lockSettings() {
	hasPIN := func() bool { return a.conf().PINHash != "" }
	on := ui.NewSignal(a.cfg.Peek().PINHash != "")
	ui.Watch(hasPIN, func(v, _ bool) { on.Set(v) })
	ui.Watch(on.Get, func(v, _ bool) {
		switch {
		case v == ui.Untrack(hasPIN):
		case v:
			// The PIN is set once chosen; until then the box stays off.
			on.Set(false)
			a.pinSetup.show()
		default:
			a.setting(func(st *settings.Settings) { st.PINHash, st.TouchID = "", false })
		}
	})
	ui.Checkbox(on, "Ask for a PIN on opening and after the screen locks")
	ui.Show(hasPIN, func() {
		if a.touchIDAvailable {
			ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.TouchID }), "Unlock with Touch ID")
		}
		ui.Button("Change PIN…").OnClick(a.pinSetup.show)
	})
}

func (a *App) pinSetupView() {
	d := &a.pinSetup
	ok := func() bool { return len(d.pin.Get()) >= minPINLength && d.pin.Get() == d.again.Get() }
	save := func() {
		if !ui.Untrack(ok) {
			return
		}
		hash := hashPIN(d.pin.Peek())
		a.setting(func(st *settings.Settings) { st.PINHash = hash })
		d.open.Set(false)
		d.pin.Set("")
		d.again.Set("")
	}
	ui.Dialog(d.open, func(ui.Element) {
		digitsOnly(d.pin)
		digitsOnly(d.again)
		ui.Text("Choose a PIN").Style(s.FontSize(16), bold)
		ui.TextInput(d.pin).Placeholder(fmt.Sprintf("At least %d digits", minPINLength)).Password(true).Label("PIN").AutoFocus().Style(s.Width(280))
		ui.TextInput(d.again).Placeholder("PIN again").Password(true).OnSubmit(save).Label("PIN again").Style(s.Width(280))
		ui.Show(func() bool { return d.again.Get() != "" && d.pin.Get() != d.again.Get() }, func() {
			ui.Text("The PINs differ.").Style(small, s.TextColor(s.Palette.Danger))
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").OnClick(func() { d.open.Set(false) })
			ui.PrimaryButton("Save").Disabled(func() bool { return !ok() }).OnClick(save)
		})
	})
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// hashPIN returns the PIN's hash, salted, as checkPIN reads it.
func hashPIN(pin string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, pin, salt, pinIterations, 32)
	if err != nil {
		panic(err)
	}
	enc := base64.RawStdEncoding
	return "pbkdf2-sha256$" + strconv.Itoa(pinIterations) + "$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(key)
}

// checkPIN reports whether pin is the one hashed.
func checkPIN(hash, pin string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pin, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
