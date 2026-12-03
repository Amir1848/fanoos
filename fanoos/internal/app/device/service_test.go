package device

import "testing"

func TestNormalizeChipID(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"AA:BB:CC:DD:EE:FF", "AA:BB:CC:DD:EE:FF", false},
		{"aa:bb:cc:dd:ee:ff", "AA:BB:CC:DD:EE:FF", false},
		{"aa-bb-cc-dd-ee-ff", "AA:BB:CC:DD:EE:FF", false},
		{"aabbccddeeff", "AA:BB:CC:DD:EE:FF", false},
		{"  aa:bb:cc:dd:ee:ff  ", "AA:BB:CC:DD:EE:FF", false},
		{"AABBCCDDEEFF", "AA:BB:CC:DD:EE:FF", false},
		// wrong length
		{"AA:BB:CC:DD:EE", "", true},
		{"AA:BB:CC:DD:EE:FF:00", "", true},
		{"", "", true},
		// invalid characters
		{"AA:BB:CC:DD:EE:GG", "", true},
		{"AA:BB:CC:DD:EE:F!", "", true},
	}

	for _, c := range cases {
		got, err := NormalizeChipID(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("NormalizeChipID(%q): expected error, got %q", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeChipID(%q): unexpected error: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("NormalizeChipID(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
