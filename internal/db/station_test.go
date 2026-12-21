package db

import (
	"path/filepath"
	"testing"
)

func TestAddStation(t *testing.T) {
	d := open(t)
	id, err := d.AddStation("Radio RaBe", "https://stream.rabe.ch/livestream/rabe-hd.mp3")
	if err != nil {
		t.Fatal(err)
	}
	src, err := d.Source(id)
	if err != nil || src.Name != "Radio RaBe" || src.URL != "https://stream.rabe.ch/livestream/rabe-hd.mp3" {
		t.Fatalf("source = %+v, %v", src, err)
	}
	if _, err := d.AddStation("Again", "https://stream.rabe.ch/livestream/rabe-hd.mp3"); err == nil {
		t.Fatal("the same station twice")
	}
	// A folder or share has no name.
	other, _ := d.AddSource("file:///music", "", "")
	if s, _ := d.Source(other); s.Name != "" {
		t.Fatalf("a folder has the name %q", s.Name)
	}
}

func TestMigrationToStationsRunsTwice(t *testing.T) {
	// A start that added the column but stopped before writing the version
	// must not fail the next one.
	p := filepath.Join(t.TempDir(), "t.db")
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	d.AddStation("Kept", "http://radio.example/stream")
	d.sql.Exec(`PRAGMA user_version = 1`)
	d.Close()

	d, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	all, err := d.Sources()
	if err != nil || len(all) != 1 || all[0].Name != "Kept" {
		t.Fatalf("sources = %+v, %v", all, err)
	}
}
