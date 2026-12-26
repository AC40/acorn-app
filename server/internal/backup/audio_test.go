package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func putFile(t *testing.T, text string, parts ...string) {
	t.Helper()
	f := filepath.Join(parts...)
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAudioOfCallsIsLeftOutUnlessAsked(t *testing.T) {
	t.Parallel()
	e := setup(t)
	putFile(t, "sound", e.data, AudioFolder, "m1", "mix.mp3")
	putFile(t, "code", e.data, "joiner", "compose.yaml")
	putFile(t, "note", e.data, "bots", "ada", "note.md")
	has := func(leaveOut ...string) map[string]bool {
		list, _, _, err := collect(context.Background(), e.data, leaveOut...)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, f := range list {
			m[f.rel] = true
		}
		return m
	}
	const audio, joiner, note = "meetings/m1/mix.mp3", "joiner/compose.yaml", "bots/ada/note.md"
	if m := has(); !m[audio] || m[joiner] || !m[note] {
		t.Errorf("with audio: %v", m)
	}
	if m := has(AudioFolder); m[audio] || m[joiner] || !m[note] {
		t.Errorf("without audio: %v", m)
	}
}

// A restore adds the calls of the backup and never takes a recording away.
func TestRestoreOnlyAddsAudio(t *testing.T) {
	t.Parallel()
	read := func(parts ...string) string {
		b, _ := os.ReadFile(filepath.Join(parts...))
		return string(b)
	}
	data := t.TempDir()
	p := &plan{Stage: stagePrefix + "1", Old: oldPrefix + "1", Swapping: true, Entries: []string{dbName, AudioFolder}}
	putFile(t, "old", data, dbName)
	putFile(t, "here", data, AudioFolder, "m1", "mix.mp3")
	putFile(t, "new", data, p.Stage, dbName)
	putFile(t, "from the backup", data, p.Stage, AudioFolder, "m1", "mix.mp3")
	putFile(t, "from the backup", data, p.Stage, AudioFolder, "m2", "mix.mp3")
	for range 2 { // the second time is a start after a crash
		if err := p.swap(data); err != nil {
			t.Fatal(err)
		}
	}
	if a, b, c := read(data, dbName), read(data, AudioFolder, "m1", "mix.mp3"), read(data, AudioFolder, "m2", "mix.mp3"); a != "new" || b != "here" || c != "from the backup" {
		t.Errorf("after the restore: %q %q %q", a, b, c)
	}
	if err := p.swapBack(data); err != nil {
		t.Fatal(err)
	}
	if a, b := read(data, dbName), read(data, AudioFolder, "m1", "mix.mp3"); a != "old" || b != "here" {
		t.Errorf("after the way back: %q %q", a, b)
	}
}
