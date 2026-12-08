//go:build windows

package wevtapi

import "testing"

func TestBuildWinEventQuery(t *testing.T) {
	tests := []struct {
		name     string
		minLevel int
		maxLevel int
		since    string
		want     string
	}{
		{
			name: "no filters",
			want: "*",
		},
		{
			name:  "since only",
			since: "2026-12-08T00:00:00.0000000Z",
			want:  "*[System[TimeCreated[@SystemTime >= '2026-12-08T00:00:00.0000000Z']]]",
		},
		{
			name:     "max level",
			maxLevel: 4,
			want:     "*[System[Level <= 4]]",
		},
		{
			name:     "level range",
			minLevel: 1,
			maxLevel: 3,
			want:     "*[System[Level >= 1 and Level <= 3]]",
		},
		{
			name:     "exact level",
			minLevel: 1,
			maxLevel: 1,
			want:     "*[System[Level = 1]]",
		},
		{
			name:     "since and level",
			minLevel: 1,
			maxLevel: 2,
			since:    "2026-12-08T00:00:00.0000000Z",
			want:     "*[System[TimeCreated[@SystemTime >= '2026-12-08T00:00:00.0000000Z'] and Level >= 1 and Level <= 2]]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildWinEventQuery(tt.minLevel, tt.maxLevel, tt.since); got != tt.want {
				t.Fatalf("buildWinEventQuery(%d, %d, %q) = %q, want %q", tt.minLevel, tt.maxLevel, tt.since, got, tt.want)
			}
		})
	}
}
