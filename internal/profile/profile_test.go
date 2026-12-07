package profile

import (
	"testing"
)

func TestSaveLoadClearRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)

	userID := int64(42)
	if st := Load(userID); st != nil {
		t.Fatalf("expected nil, got %+v", st)
	}
	if Active(userID) {
		t.Fatal("expected inactive")
	}
	if err := Save(userID, &State{Active: true}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	st := Load(userID)
	if st == nil || !st.Active {
		t.Fatalf("expected active state, got %+v", st)
	}
	if !Active(userID) {
		t.Fatal("Active() = false, want true")
	}
	if err := Clear(userID); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if st := Load(userID); st != nil {
		t.Fatalf("expected nil after clear, got %+v", st)
	}
	if Active(userID) {
		t.Fatal("expected inactive after clear")
	}
}
