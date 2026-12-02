package termimg

import (
	"github.com/charmbracelet/x/ansi"

	"image"
	"image/color"
	"os"
	"strings"
	"testing"
)

func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x + y) % 256), 255})
		}
	}
	return img
}

func TestEncodeSixelShape(t *testing.T) {
	s := EncodeSixel(gradient(40, 25))
	if !strings.HasPrefix(s, "\x1bP0;1;0q\"1;1;40;25") || !strings.HasSuffix(s, "\x1b\\") {
		t.Fatalf("bad framing: %q…%q", s[:20], s[len(s)-4:])
	}
	if bands := strings.Count(s, "-"); bands != 5 { // ceil(25/6)
		t.Fatalf("%d bands, want 5", bands)
	}
	if strings.ContainsAny(s, "\n\r") {
		t.Fatal("sixel must stay on one line for the renderer")
	}
	if n := strings.Count(s, ";2;"); n > 256 {
		t.Fatalf("%d colour registers, max 256", n)
	}
}

func TestEncodeSixelRunLength(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 6))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	s := EncodeSixel(img)
	if !strings.Contains(s, "!100~") {
		t.Fatalf("a flat band should compress to one run: %q", s)
	}
}

func TestWriterRedrawsOnlyWhenNeeded(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() }) // before the dir goes: Windows keeps open files
	w := NewWriter(f, Sixel)
	img := &Image{Key: "a", Pix: gradient(20, 20), Cols: 2, Rows: 1}

	frame := "header\n  " + Marker + "  info\nfooter"
	w.Update(frame, []*Image{img})
	if len(w.want) != 1 || w.want[0].row != 1 || w.want[0].col != 2 {
		t.Fatalf("placement %+v, want row 1 col 2", w.want)
	}

	size := func() int64 { st, _ := f.Stat(); return st.Size() }
	_, _ = w.Write([]byte("frame1"))
	afterFirst := size()
	if afterFirst <= int64(len("frame1")) {
		t.Fatal("image not drawn after the first frame")
	}

	// Same rows again: nothing extra.
	w.Update(frame, []*Image{img})
	_, _ = w.Write([]byte("frame2"))
	if got := size() - afterFirst; got != int64(len("frame2")) {
		t.Fatalf("redrew without a reason (%d extra bytes)", got-int64(len("frame2")))
	}

	// Text beside the image changes: the image's cells are skipped over,
	// so it is not erased and needs no redraw.
	before := size()
	out := w.Update("header\n  "+Marker+"  INFO\nfooter", []*Image{img})
	_, _ = w.Write([]byte("frame3"))
	if size()-before != int64(len("frame3")) {
		t.Fatal("redrew although only text beside it changed")
	}
	if want := "\x1b[2C"; !strings.Contains(strings.Split(out, "\n")[1], want) {
		t.Fatalf("image cells not skipped: %q", out)
	}

	// A change elsewhere does not touch it.
	before = size()
	w.Update("HEADER\n  "+Marker+"  INFO\nfooter", []*Image{img})
	_, _ = w.Write([]byte("frame4"))
	if size()-before != int64(len("frame4")) {
		t.Fatal("redrew for a change on another row")
	}

	// Gone from the frame: nothing to draw.
	w.Update("other page", []*Image{img})
	before = size()
	_, _ = w.Write([]byte("frame5"))
	if size()-before != int64(len("frame5")) {
		t.Fatal("drew an image that is not on screen")
	}
}

func TestWriterTwoImages(t *testing.T) {
	f, _ := os.CreateTemp(t.TempDir(), "out")
	t.Cleanup(func() { f.Close() })
	w := NewWriter(f, Sixel)
	a := &Image{Key: "a", Pix: gradient(20, 20), Cols: 2, Rows: 1}
	b := &Image{Key: "b", Pix: gradient(20, 20), Cols: 3, Rows: 1}
	frame := "  " + MarkerFor(0) + "  top\nmid\n " + MarkerFor(1) + "   bottom"
	out := w.Update(frame, []*Image{a, b})
	if len(w.want) != 2 {
		t.Fatalf("placed %d images, want 2", len(w.want))
	}
	got := map[string][2]int{}
	for _, p := range w.want {
		got[p.Key] = [2]int{p.row, p.col}
	}
	if got["a"] != [2]int{0, 2} || got["b"] != [2]int{2, 1} {
		t.Fatalf("placements %v", got)
	}
	if strings.Contains(out, Marker) {
		t.Fatalf("markers left in the frame: %q", out)
	}
	size := func() int64 { st, _ := f.Stat(); return st.Size() }
	_, _ = w.Write([]byte("f1"))
	before := size()
	// Only b moves: a is not sent again.
	w.Update("  "+MarkerFor(0)+"  top\n "+MarkerFor(1)+"   bottom", []*Image{a, b})
	_, _ = w.Write([]byte("f2"))
	sent := size() - before - 2
	one := int64(len(EncodeSixel(b.Pix)))
	if sent < one || sent >= 2*one {
		t.Fatalf("sent %d bytes, want b alone (~%d)", sent, one)
	}
}

func TestSkipCells(t *testing.T) {
	got := SkipCells("ab\x1b[1mcdef\x1b[0mgh", 2, 3)
	if !strings.HasPrefix(got, "ab") || !strings.Contains(got, "\x1b[3C") || !strings.HasSuffix(ansi.Strip(got), "fgh") {
		t.Fatalf("got %q", got)
	}
}

func TestKittyTransmitsOnce(t *testing.T) {
	f, _ := os.CreateTemp(t.TempDir(), "out")
	t.Cleanup(func() { f.Close() })
	w := NewWriter(f, Kitty)
	img := &Image{Key: "a", Pix: gradient(8, 8), Cols: 2, Rows: 1}
	w.Update(Marker, []*Image{img})
	_, _ = w.Write(nil)
	w.Invalidate()
	_, _ = w.Write(nil)
	b, _ := os.ReadFile(f.Name())
	if n := strings.Count(string(b), "a=t"); n != 1 {
		t.Fatalf("transmitted %d times, want once", n)
	}
	if n := strings.Count(string(b), "a=p"); n != 2 {
		t.Fatalf("placed %d times, want 2", n)
	}
}
