package helper

import "testing"

func TestParseSizeCommonUnits(t *testing.T) {
	for input, want := range map[string]int64{"1.5GB": 1610612736, "1TB": 1 << 40, "30 MB": 30 << 20, "30MIB": 30 << 20} {
		got, err := ParseSize(input)
		if err != nil || got != want {
			t.Errorf("%s: got %d, %v; want %d", input, got, err, want)
		}
	}
	if _, err := ParseSize("30BAD"); err == nil {
		t.Fatal("unknown unit accepted")
	}
}
