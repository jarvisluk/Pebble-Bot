package config

import "testing"

func BenchmarkR12_ResolveLocation(b *testing.B) {
	zones := []string{"Asia/Tokyo", "UTC", "America/New_York", "Europe/London"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		loc, err := ResolveLocation(zones[i%len(zones)])
		if err != nil || loc == nil {
			b.Fatalf("ResolveLocation: err=%v", err)
		}
	}
}

func BenchmarkR12_ParseCron(b *testing.B) {
	exprs := []string{"*/15 * * * *", "0 9 * * 1-5", "30 2 * * *", "@hourly"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sched, err := ParseCron(exprs[i%len(exprs)])
		if err != nil || sched == nil {
			b.Fatalf("ParseCron: err=%v", err)
		}
	}
}

func BenchmarkR12_ScheduleConfig_Validate(b *testing.B) {
	sc := ScheduleConfig{
		ID:             "daily-health-check",
		Name:           "Daily Health Check",
		Prompt:         "Check system health and summarize.",
		Cron:           "0 9 * * 1-5",
		DailyAt:        "09:30",
		Timezone:       "Asia/Tokyo",
		MainDelivery:   RoutineDeliveryReceipt,
		TargetDevice:   "node:mac-mini-01",
		FailoverPolicy: RoutineFailoverAuto,
		OnError:        RoutineOnErrorNotify,
		PermissionMode: "auto",
		Model:          "anthropic/claude-sonnet-4-6",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sc.Validate(); err != nil {
			b.Fatalf("Validate: %v", err)
		}
	}
}

func BenchmarkR12_SlugifyRoutineID(b *testing.B) {
	names := []string{"Daily Health Check", "Weekly Backup & Sync (Prod)", "  API Latency Monitor 24/7  "}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s := slugifyRoutineID(names[i%len(names)]); s == "" {
			b.Fatal("empty slug")
		}
	}
}

func TestR12_ValidateHelpers(t *testing.T) {
	loc1, err := ResolveLocation("Asia/Tokyo")
	if err != nil || loc1 == nil {
		t.Fatalf("ResolveLocation valid: %v", err)
	}
	loc2, err := ResolveLocation(" Asia/Tokyo ")
	if err != nil || loc2 != loc1 {
		t.Fatalf("ResolveLocation cached mismatch: %v", err)
	}
	if _, err := ResolveLocation("Invalid/Zone_Does_Not_Exist"); err == nil {
		t.Fatal("expected error for invalid timezone")
	}

	s1, err := ParseCron("*/15 * * * *")
	if err != nil || s1 == nil {
		t.Fatalf("ParseCron valid: %v", err)
	}
	s2, err := ParseCron(" */15 * * * * ")
	if err != nil || s2 == nil {
		t.Fatalf("ParseCron cached: %v", err)
	}
	if _, err := ParseCron("not a cron"); err == nil {
		t.Fatal("expected error for invalid cron")
	}

	dailyCases := []struct {
		v    string
		want bool
	}{
		{"00:00", true},
		{"09:30", true},
		{"23:59", true},
		{"24:00", false},
		{"12:60", false},
		{"9:30", false},
		{"ab:cd", false},
		{"", false},
	}
	for _, tc := range dailyCases {
		if got := isValidDailyAt(tc.v); got != tc.want {
			t.Errorf("isValidDailyAt(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}

	slugCases := []struct {
		in, want string
	}{
		{"Daily Health Check", "daily-health-check"},
		{"  API_Monitor 24/7!  ", "api_monitor-24-7"},
		{"日本語テスト", "routine"},
		{"", "routine"},
	}
	for _, tc := range slugCases {
		if got := slugifyRoutineID(tc.in); got != tc.want {
			t.Errorf("slugifyRoutineID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
