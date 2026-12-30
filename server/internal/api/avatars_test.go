package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"slices"
	"strings"
	"sync"
	"testing"

	"acorn/internal/botfile"
	"acorn/internal/domain"
)

const swan = `{"tiles":["middle 1.6 0.2 up-right 4","half 0.3 -0.6 down 7 1.3","slant -0.9 0.3 right 8","square -1 1.2 up 8","small -1.9 1.2 left 1"],"eyes":[[-0.95,1.25]],"eyeSize":0.9}`

func aPicture(w, h int) string {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func aFigure(t *testing.T) *domain.AvatarFigure {
	t.Helper()
	h := &domain.AvatarFigure{Name: "Crab", Order: []string{"slant", "square", "d", "e", "a", "b", "c"}, Eyes: []domain.AvatarEye{{Tile: "a", X: -0.72, Y: 0.38}}, EyeSize: 1,
		Tiles: []domain.AvatarTile{{Y: 0.95, Angle: 180}, {Y: 0.95, Angle: 270}, {Y: -1.12, Angle: 45}, {X: -2, Y: 0.9}, {X: 2, Y: 0.9, Angle: 90}, {Y: 0.25, Angle: 45}, {X: 0.55, Y: -1.05, Angle: 20, Flip: true}},
		Talk:  []domain.AvatarMove{{Tile: "c", X: 0.1, Y: -0.3, Turn: 1, Speed: 1}}, Life: []domain.AvatarMove{{Tile: "slant", X: 0.1, Y: 0.1, Turn: 6, Speed: 2}}}
	if err := h.Check(); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestDrawShapes(t *testing.T) {
	var asked string
	h := newHarness(t, nil)
	var mu sync.Mutex
	h.fake.Review = func(prompt string) string {
		mu.Lock()
		defer mu.Unlock()
		asked = prompt
		return swan
	}
	b := h.createBot("Ada", map[string]any{"instructions": "The secret garden"})
	var out struct{ Shapes []domain.AvatarFigure }
	h.do("POST", "/api/avatar-shapes", map[string]any{"idea": " an egg ", "botId": b.ID}, 200, &out)
	if len(out.Shapes) != 1 || out.Shapes[0].Name != "an egg" || asked != "" {
		t.Fatalf("%+v, asked %s", out, asked)
	}
	for _, wish := range []map[string]any{{"idea": "an egg", "botId": b.ID, "again": true}, {"idea": "a gnome on stilts", "brain": b.Brain}} {
		asked = ""
		h.do("POST", "/api/avatar-shapes", wish, 200, &out)
		if len(out.Shapes) != 1 || !strings.Contains(asked, wish["idea"].(string)) || strings.Contains(asked, "secret garden") {
			t.Fatalf("%+v, asked %s", out, asked)
		}
	}
	h.do("POST", "/api/avatar-shapes", map[string]any{"idea": "a gnome", "botId": b.ID, "from": out.Shapes[0], "change": "longer beard"}, 200, &out)
	if !strings.Contains(asked, "longer beard") {
		t.Fatal(asked)
	}
	for _, bad := range []map[string]any{{"botId": b.ID}, {"idea": "x"}, {"idea": "x", "botId": b.ID, "from": out.Shapes[0]}, {"idea": strings.Repeat("x", 301), "botId": b.ID}} {
		h.do("POST", "/api/avatar-shapes", bad, 400, nil)
	}
	h.do("POST", "/api/avatar-shapes", map[string]any{"idea": "x", "botId": "nobody"}, 404, nil)
}

func TestOwnAvatar(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	put := func(a domain.Avatar, want int) (out domain.Bot) {
		h.do("PATCH", "/api/bots/"+b.ID, map[string]any{"avatar": a}, want, &out)
		return out
	}
	own := domain.Avatar{Colors: []string{"#112233"}, Shape: "fox", Figure: aFigure(t), Picture: aPicture(256, 256)}
	saved := put(own, 200).Avatar
	x, _ := json.Marshal(own)
	if y, _ := json.Marshal(saved); !bytes.Equal(x, y) {
		t.Fatalf("saved %s", y)
	}
	noTiles, nine := *own.Figure, *own.Figure
	noTiles.Tiles = nil
	nine.Tiles = append(slices.Clone(nine.Tiles), domain.AvatarTile{X: 1, Size: 1.2, Tone: domain.Ptr(0.0)}, domain.AvatarTile{})
	nine.Order, nine.Talk, nine.Life = []string{"f", "a"}, nil, nil
	if got := put(domain.Avatar{Figure: &nine}, 200).Avatar.Figure; len(got.Tiles) != 9 || got.Tiles[7].Size != 1.2 || got.Tiles[7].Tone == nil {
		t.Fatalf("%+v", got)
	}
	twice, hiddenEye, huge := nine, nine, nine
	twice.Order = []string{"a", "f", "a"}
	hiddenEye.Order = []string{"f", "g"}
	huge.Tiles = slices.Clone(nine.Tiles)
	huge.Tiles[7].Size = 3
	put(own, 200)
	for _, bad := range []domain.Avatar{{Figure: &noTiles}, {Figure: &twice}, {Figure: &hiddenEye}, {Figure: &huge}, {Picture: "%"}, {Picture: "aGVsbG8="}, {Picture: aPicture(200, 100)}, {Picture: aPicture(600, 600)}, {Picture: strings.Repeat("A", 90_000)}} {
		put(bad, 400)
	}
	data := h.do("POST", "/api/bots/"+b.ID+"/share", map[string]any{}, 200, nil)
	var in botfile.Import
	h.sendRaw("POST", "/api/bot-imports", "application/vnd.acorn.bot+zip", data, 201, &in)
	if y, _ := json.Marshal(in.Avatar); !bytes.Equal(x, y) {
		t.Fatalf("imported %s", y)
	}
	var copied domain.Bot
	h.do("POST", "/api/bots/"+b.ID+"/duplicate", map[string]any{}, 201, &copied)
	if copied.Avatar.Figure != nil || copied.Avatar.Picture != "" || copied.Avatar.Shape == "fox" {
		t.Fatalf("%+v", copied.Avatar)
	}
}
