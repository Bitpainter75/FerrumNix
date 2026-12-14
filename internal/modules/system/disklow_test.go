package system

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/store"
)

func TestDiskLowReportsOnce(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got []string
	m := &Module{db: db}
	m.SetNotifier(func(_ context.Context, kind, title, body, _ string) error {
		got = append(got, kind+" "+title+" "+body)
		return nil
	})
	const gb = 1 << 30
	for i, c := range []struct {
		free, total uint64
		want        int
	}{
		{150 * gb, 2000 * gb, 0}, // unter zehn Prozent, aber reichlich
		{20 * gb, 100 * gb, 0},
		{9 * gb, 100 * gb, 1},
		{9 * gb, 100 * gb, 1},
		{11 * gb, 100 * gb, 1}, // noch nicht wieder frei
		{9 * gb, 100 * gb, 1},
		{13 * gb, 100 * gb, 1},
		{9 * gb, 100 * gb, 2},
		{0, 0, 2}, // nicht zu ermitteln
	} {
		if _, err := m.checkDisks(context.Background(), []Disk{{AreaID: 3, Label: "Fotos", Free: c.free, Total: c.total}}); err != nil {
			t.Fatal(err)
		}
		if len(got) != c.want {
			t.Fatalf("step %d: %v", i, got)
		}
	}
	if got[0] != "disk_low Fotos 9663676416|107374182400" {
		t.Fatalf("note %q", got[0])
	}
}
