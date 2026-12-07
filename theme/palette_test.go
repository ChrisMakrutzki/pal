package theme

import "testing"

func TestParsePalette(t *testing.T) {
	s := "\x1b]4;1;rgb:ffff/0000/8080\x1b\\" + "\x1b]4;2;rgb:d5/f9/e3\x07" + "\x1b]4;3;rgb:f/0/8\x07" + "\x1b]4;4;garbage\x07" + "\x1b[12;1R"
	p := parsePalette(s)
	want := map[int]string{1: "#ff0080", 2: "#d5f9e3", 3: "#ff0088"}
	if len(p) != len(want) {
		t.Fatalf("got %v", p)
	}
	for n, hex := range want {
		if p[n].Hex() != hex {
			t.Errorf("%d: %s, want %s", n, p[n].Hex(), hex)
		}
	}
}

func TestANSIFallsBack(t *testing.T) {
	paletteOnce.Do(func() {}) // as if the terminal said nothing
	if got := ANSI(2, "#3FB950"); got != "#3FB950" {
		t.Errorf("got %s", got)
	}
}
