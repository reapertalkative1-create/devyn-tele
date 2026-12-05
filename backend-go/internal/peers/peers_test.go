package peers

import "testing"

func TestParseRefForms(t *testing.T) {
	cases := []struct {
		raw      string
		username string
		invite   string
		numeric  int64
		wantErr  bool
	}{
		{raw: "@itviet", username: "itviet"},
		{raw: "itviet", username: "itviet"},
		{raw: "https://t.me/itviet", username: "itviet"},
		{raw: "t.me/itviet", username: "itviet"},
		{raw: "t.me/s/itviet/", username: "itviet"},
		{raw: "t.me/+AbCdEfGhIj", invite: "AbCdEfGhIj"},
		{raw: "https://t.me/joinchat/AbCdEfGhIj", invite: "AbCdEfGhIj"},
		{raw: "-1001234567890", numeric: -1001234567890},
		{raw: "", wantErr: true},
		{raw: "hello world", wantErr: true},
		{raw: "@", wantErr: true},
	}
	for _, tc := range cases {
		got, err := Parse(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("Parse(%q) expected error", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Fatalf("Parse(%q) unexpected error: %v", tc.raw, err)
		}
		if got.Username != tc.username || got.Invite != tc.invite || got.NumericID != tc.numeric {
			t.Fatalf("Parse(%q) = %+v, want username=%q invite=%q numeric=%d",
				tc.raw, got, tc.username, tc.invite, tc.numeric)
		}
	}
}

func TestParseRefIsInvite(t *testing.T) {
	ref, err := Parse("t.me/+AbCdEfGhIj")
	if err != nil {
		t.Fatal(err)
	}
	if !ref.IsInvite() {
		t.Fatal("expected invite reference")
	}
	username, err := Parse("@itviet")
	if err != nil {
		t.Fatal(err)
	}
	if username.IsInvite() {
		t.Fatal("username must not be treated as invite")
	}
}
