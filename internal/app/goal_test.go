package app

import "testing"

func TestIsTaskGoal(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"apa kabar", false},
		{"Apa kabar?", false},
		{"halo", false},
		{"makasih", false},
		{"ok", false},
		{"lanjut", false},
		{"siap", false},
		{"wkwk", false},
		{"buatkan laporan penjualan mingguan", true},
		{"tolong cek file main.go", true},
		{"fix bug di internal/app/app.go", true},
		{"https://example.com cek ini", true},
		{"deploy ke server", true},
		{"ya", false},
	}
	for _, tc := range cases {
		if got := isTaskGoal(tc.msg); got != tc.want {
			t.Fatalf("isTaskGoal(%q)=%v want %v", tc.msg, got, tc.want)
		}
	}
}

func TestUpdateGoalIfTask(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	chatID := int64(42)
	updateGoalIfTask(chatID, "buat laporan penjualan")
	if got := loadGoal(chatID); got != "buat laporan penjualan" {
		t.Fatalf("goal=%q", got)
	}
	updateGoalIfTask(chatID, "apa kabar")
	if got := loadGoal(chatID); got != "buat laporan penjualan" {
		t.Fatalf("social should not overwrite: %q", got)
	}
	updateGoalIfTask(chatID, "sekarang tambahkan grafik")
	if got := loadGoal(chatID); got != "sekarang tambahkan grafik" {
		t.Fatalf("task should overwrite: %q", got)
	}
}
