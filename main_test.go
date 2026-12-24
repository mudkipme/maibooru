package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
)

func TestMain(m *testing.M) {
	os.Exit(apptest.Run(m))
}

func TestDesktopFileDialogs(t *testing.T) {
	apptest.Reset()
	w := mygo.NewWindow(mygo.WindowOptions{Title: "Maibooru"})
	defer w.Destroy()
	d := desktop{win: func() *mygo.Window { return w }}
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "one.png"), filepath.Join(dir, "two.webm")}
	apptest.AnswerOpen(files)
	if got, err := d.OpenFiles(); err != nil || !slices.Equal(got, files) {
		t.Fatalf("OpenFiles = %v, %v", got, err)
	}
	apptest.AnswerOpen([]string{dir})
	if got, err := d.ChooseFolder(); err != nil || got != dir {
		t.Fatalf("ChooseFolder = %q, %v", got, err)
	}
	apptest.AnswerSave(files[0])
	if got, err := d.SaveFile("one.png"); err != nil || got != files[0] {
		t.Fatalf("SaveFile = %q, %v", got, err)
	}
	dialogs := apptest.Dialogs()
	open, folder, save := dialogs[0].Open, dialogs[1].Open, dialogs[2].Save
	if open.Parent != w || !open.Multiple || !slices.Contains(open.Filters[0].Extensions, "webm") {
		t.Errorf("upload dialog = %+v", open)
	}
	if folder.Parent != w || !folder.Directory || !folder.CreateDirectories {
		t.Errorf("folder dialog = %+v", folder)
	}
	if save.Parent != w || filepath.Base(save.DefaultPath) != "one.png" {
		t.Errorf("save dialog = %+v", save)
	}
	if got, err := d.ChooseFolder(); err != nil || got != "" {
		t.Errorf("canceling ChooseFolder = %q, %v", got, err)
	}
}
