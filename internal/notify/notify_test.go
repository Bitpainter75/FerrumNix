package notify

import (
	"context"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

func TestNotifications(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	users := auth.NewUsers(db)
	anna, _ := users.CreateFirstAdmin(ctx, "anna", "kennwort-1234")
	ben, _ := users.Create(ctx, "ben", "kennwort-1234", false)
	s := New(db)

	s.Create(ctx, anna.ID, KindInbox, "Eingang", "2", "/m/files/docs?inbox=1")
	s.Create(ctx, anna.ID, KindOCRFailed, "scan.pdf", "timeout", "")
	s.Create(ctx, ben.ID, KindInbox, "Eingang", "1", "")

	unread, items, err := s.List(ctx, anna.ID, 0)
	if err != nil || unread != 2 || len(items) != 2 || items[0].Kind != KindOCRFailed || items[1].Link == "" {
		t.Fatalf("list: %d %+v %v", unread, items, err)
	}

	// Ben kann Annas Hinweise nicht als gelesen markieren.
	s.MarkRead(ctx, ben.ID, []int64{items[0].ID})
	if unread, _, _ := s.List(ctx, anna.ID, 0); unread != 2 {
		t.Fatalf("foreign mark read: %d", unread)
	}
	s.MarkRead(ctx, anna.ID, []int64{items[0].ID})
	unread, items, _ = s.List(ctx, anna.ID, 0)
	if unread != 1 || !items[0].Read || items[1].Read {
		t.Fatalf("mark read: %d %+v", unread, items)
	}
	s.MarkAllRead(ctx, anna.ID)
	if unread, _, _ := s.List(ctx, anna.ID, 0); unread != 0 {
		t.Fatalf("mark all: %d", unread)
	}
	if unread, _, _ := s.List(ctx, ben.ID, 0); unread != 1 {
		t.Fatalf("ben untouched: %d", unread)
	}
}

func TestNotificationsAreCapped(t *testing.T) {
	db, _ := store.Open(":memory:")
	defer db.Close()
	ctx := context.Background()
	u, _ := auth.NewUsers(db).CreateFirstAdmin(ctx, "anna", "kennwort-1234")
	s := New(db)
	for i := 0; i < keepPerUser+20; i++ {
		s.Create(ctx, u.ID, KindInbox, "x", "", "")
	}
	var n int
	db.QueryRow("SELECT COUNT(*) FROM notifications WHERE user_id = ?", u.ID).Scan(&n)
	if n != keepPerUser {
		t.Fatalf("%d notifications kept", n)
	}
}

func TestHookIsCalledForNewNotifications(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	users := auth.NewUsers(db)
	u, _ := users.CreateFirstAdmin(context.Background(), "anna", "kennwort-1234")
	s := New(db)
	var got []string
	s.SetHook(func(userID int64, event, kind, title, body, link string) {
		if event != kind {
			t.Errorf("event %q for kind %q", event, kind)
		}
		got = append(got, kind+"|"+title+"|"+body+"|"+link)
		if userID != u.ID {
			t.Errorf("hook for user %d", userID)
		}
	})
	if err := s.Create(context.Background(), u.ID, KindInbox, "Eingang", "2", "/m/files/docs?inbox=1"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "inbox|Eingang|2|/m/files/docs?inbox=1" {
		t.Fatalf("hook calls: %v", got)
	}
	// Scheitert das Anlegen, gibt es keinen Push.
	if err := s.Create(context.Background(), 9999, KindInbox, "x", "1", "/"); err == nil {
		t.Fatal("notification for missing user accepted")
	}
	if len(got) != 1 {
		t.Fatalf("hook called for failed insert: %v", got)
	}
}
