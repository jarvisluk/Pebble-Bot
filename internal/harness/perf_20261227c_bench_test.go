package harness

import "testing"

func TestUnmarshalACPConfigValueParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"  null  ", "", false},
		{`"claude-sonnet-4"`, "claude-sonnet-4", false},
		{`"escaped \"quote\""`, `escaped "quote"`, false},
		{"true", "true", false},
		{"false", "false", false},
		{"  42  ", "42", false},
		{"3.14", "3.14", false},
		{"-1", "-1", false},
		{"{}", "", true},
		{"[]", "", true},
		{"invalid", "", true},
		{`"unterminated`, "", true},
	}
	for _, tc := range cases {
		got, err := unmarshalACPConfigValue([]byte(tc.in))
		if (err != nil) != tc.wantErr {
			t.Errorf("unmarshalACPConfigValue(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("unmarshalACPConfigValue(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func BenchmarkUnmarshalACPConfigValue_String(b *testing.B) {
	in := []byte(`"claude-sonnet-4-20250514"`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = unmarshalACPConfigValue(in)
	}
}

func BenchmarkUnmarshalACPConfigValue_Bool(b *testing.B) {
	in := []byte(`true`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = unmarshalACPConfigValue(in)
	}
}

func BenchmarkUnmarshalACPConfigValue_Number(b *testing.B) {
	in := []byte(`128000`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = unmarshalACPConfigValue(in)
	}
}
