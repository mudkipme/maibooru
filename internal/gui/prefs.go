package gui

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/settings"
)

type settingsPage struct {
	cacheSize *ui.Signal[int64]
}

func newSettingsPage() settingsPage {
	return settingsPage{cacheSize: ui.NewSignal[int64](0)}
}

// settingSignal returns a signal of a setting, following it, which saves
// the settings as it changes, once it rests when later.
func settingSignal[T comparable](a *App, field func(*settings.Settings) *T, later bool) *ui.Signal[T] {
	read := func(st settings.Settings) T { return *field(&st) }
	v := ui.NewSignal(read(a.cfg.Peek()))
	ui.Watch(func() T { return read(a.cfg.Get()) }, func(x, _ T) { v.Set(x) })
	ui.Watch(v.Get, func(x, _ T) {
		if read(a.cfg.Peek()) == x {
			return
		}
		if later {
			a.cfg.Update(func(st *settings.Settings) { *field(st) = x })
			a.saveLater()
			return
		}
		a.setting(func(st *settings.Settings) { *field(st) = x })
	})
	return v
}

// settingBool returns a signal of a setting that is on or off.
func (a *App) settingBool(field func(*settings.Settings) *bool) *ui.Signal[bool] {
	return settingSignal(a, field, false)
}

// settingChoice returns a signal of the label of a setting's value among
// values.
func settingChoice[T comparable](a *App, field func(*settings.Settings) *T, values []T, labels []string) *ui.Signal[string] {
	v := settingSignal(a, field, false)
	label := ui.NewSignal(labels[max(0, slices.Index(values, v.Peek()))])
	ui.Watch(v.Get, func(x, _ T) { label.Set(labels[max(0, slices.Index(values, x))]) })
	ui.Watch(label.Get, func(l, _ string) {
		if i := slices.Index(labels, l); i >= 0 {
			v.Set(values[i])
		}
	})
	return label
}

func (a *App) checkCache() {
	sp := a.prefs
	go func() {
		n := a.opts.Cache.Size()
		a.post(func() { sp.cacheSize.Set(n) })
	}()
}

func (a *App) settingsView() {
	sp := a.prefs
	sess := a.sess
	a.checkCache()
	ui.ScrollView().Style(fill).Children(func() {
		ui.Column().Style(s.Padding(24, 28), s.Gap(26), s.MaxWidth(680)).Children(func() {
			ui.Text("Settings").Style(s.FontSize(22), bold)

			section("Servers", func() {
				card().Style(s.Gap(0), s.Padding(0)).Children(func() {
					profiles := a.cfg.SelectFunc(func(st *settings.Settings) []settings.Profile { return st.Profiles }, slices.Equal)
					ui.For(profiles, func(p settings.Profile) string { return p.ID }, func(p settings.Profile) {
						ui.Row().Style(s.Padding(10, 14), s.Gap(10), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
							ui.Icon(iconServer).Style(muted)
							ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
								ui.Text(cmp.Or(p.Name, p.URL)).Style(oneLine)
								ui.Text(cmp.Or(p.User, "Guest")+" · "+p.URL).Style(small, muted, oneLine)
							})
							ui.Show(func() bool {
								cur := sess.Get()
								return cur != nil && cur.profile.ID == p.ID
							}, func() {
								ui.Badge("Connected")
							}, func() {
								ui.Button("Connect").OnClick(func() { a.resume(p) })
							})
						})
					})
				})
				ui.Button("Add a Server…").OnClick(a.switchServer)
			})

			section("Appearance", func() {
				themes := []settings.Theme{settings.ThemeSystem, settings.ThemeLight, settings.ThemeDark}
				theme := settingSignal(a, func(st *settings.Settings) *settings.Theme { return &st.Theme }, false)
				i := ui.NewSignal(max(0, slices.Index(themes, theme.Peek())))
				ui.Watch(theme.Get, func(t, _ settings.Theme) { i.Set(max(0, slices.Index(themes, t))) })
				ui.Watch(i.Get, func(n, _ int) { theme.Set(themes[n]) })
				ui.Segmented(i, "System", "Light", "Dark").Label("Theme").Style(s.Width(300))
			})

			section("Lock", a.lockSettings)

			section("Library", func() {
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Text("Thumbnail size").Style(s.Width(160))
					size := settingSignal(a, func(st *settings.Settings) *float64 { return &st.ThumbnailSize }, true)
					ui.Slider(size, 100, 360).Label("Thumbnail size").Style(s.Width(220))
				})
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Text("Posts loaded at once").Style(s.Width(160))
					pages := []string{"50", "100", "200"}
					ps := settingChoice(a, func(st *settings.Settings) *int { return &st.PageSize }, []int{50, 100, 200}, pages)
					ui.Select(ps, pages).Label("Posts loaded at once").Style(s.Width(100))
				})
				ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.BlurUnsafe }), "Blur unsafe thumbnails")
				ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.UnderscoresAsSpaces }), "Show underscores in tags as spaces")
				ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.ShowNotes }), "Show notes over posts")
			})

			section("Keyboard", func() {
				off := a.settingBool(func(st *settings.Settings) *bool { return &st.NoKeyShortcuts })
				on := ui.NewSignal(!off.Peek())
				ui.Watch(off.Get, func(v, _ bool) { on.Set(!v) })
				ui.Watch(on.Get, func(v, _ bool) { off.Set(!v) })
				ui.Checkbox(on, "Single keys act as shortcuts (L, F, E, A, D…)")
			})

			section("Viewer", func() {
				ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.UpscaleSmall }), "Enlarge small pictures to fit the window")
				ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.TransparencyGrid }), "Show a checkerboard behind transparent pictures")
			})

			section("Videos", func() {
				ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.AutoplayVideos }), "Play videos as they open")
				ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.MuteVideos }), "Start videos muted")
			})

			section("Uploads", func() {
				ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.KeepDuplicates }), "Upload files the server has already")
				ui.Text("Otherwise Maibooru skips them, and shows the post that has them.").Style(small, muted)
			})

			section("Downloaded Files", func() {
				ui.Text("Maibooru keeps the files of the posts it showed, to show them again at once and to drag them into other apps.").Style(muted)
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Text("Keep at most").Style(s.Width(160))
					limits := []string{"512 MB", "1 GB", "2 GB", "5 GB", "10 GB"}
					limit := settingChoice(a, func(st *settings.Settings) *int { return &st.CacheLimitMB }, []int{512, 1024, 2048, 5120, 10240}, limits)
					ui.Watch(func() int { return a.conf().CacheLimitMB }, func(mb, prev int) {
						if prev != 0 {
							go a.opts.Cache.Prune(int64(mb) << 20)
						}
					})
					ui.Select(limit, limits).Label("Keep at most").Style(s.Width(120))
				})
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Text(func() string { return formatBytes(sp.cacheSize.Get()) + " kept" }).Style(muted, s.Width(160))
					ui.Button("Clear").OnClick(func() {
						go func() {
							err := a.opts.Cache.Clear()
							a.post(func() {
								if err != nil {
									a.fail(err)
								}
								netimage.Clear()
								a.checkCache()
							})
						}()
					})
					if a.opts.Desktop != nil {
						ui.Button("Show in Folder").OnClick(func() { go a.opts.Desktop.OpenPath(a.opts.Cache.Root()) })
					}
				})
			})

			section("About", func() {
				ui.Text("Maibooru " + cmp.Or(a.opts.Version, "dev"))
				if mygo.Updater.Enabled() {
					updatePreferences()
				}
			})
		})
	})
	a.pinSetupView()
}

func updatePreferences() {
	c := ui.Current()
	checks := ui.NewSignal(updater.AutomaticChecks())
	downloads := ui.NewSignal(updater.AutomaticDownloads())
	ui.OnCleanup(updater.OnChange(func() {
		c.Post(func() {
			checks.Set(updater.AutomaticChecks())
			downloads.Set(updater.AutomaticDownloads())
		})
	}))
	ui.Checkbox(checks, "Check for updates automatically").OnChange(func() {
		updater.SetAutomaticChecks(checks.Peek())
	})
	ui.Checkbox(downloads, "Download and install updates automatically").
		Disabled(func() bool { return !checks.Get() }).
		OnChange(func() { updater.SetAutomaticDownloads(downloads.Peek()) })
	ui.Button("Check for Updates…").OnClick(updater.CheckForUpdates)
}
