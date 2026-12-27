package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	"acorn/internal/botfile"
	"acorn/internal/domain"
)

const crab = `{"tiles":{"a":{"x":0,"y":0.95,"angle":180},"b":{"x":0,"y":0.95,"angle":270},"c":{"x":0,"y":-1.12,"angle":45},"d":{"x":-2,"y":0.9,"angle":0},"e":{"x":2,"y":0.9,"angle":90},"square":{"x":0,"y":0.25,"angle":45},"slant":{"x":0.55,"y":-1.05,"angle":20}},"order":["slant","square","d","e","a","b","c"],"eyes":[{"tile":"a","x":-0.72,"y":0.38},{"tile":"b","x":0.72,"y":0.38}],"eyeSize":1,"talk":[{"tile":"c","x":0,"y":-0.3,"turn":0}]}`

// aPicture is a JPEG as the app makes one.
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
	h.fake.Review = func(prompt string) string { // sessions without tools
		asked = prompt
		return `{"candidates":[` + crab + `]}`
	}
	b := h.createBot("Ada", map[string]any{"instructions": "The secret garden"})
	var out struct{ Shapes []domain.AvatarFigure }
	h.do("POST", "/api/avatar-shapes", map[string]any{"idea": " a crab ", "botId": b.ID}, 200, &out)
	if len(out.Shapes) != 1 || out.Shapes[0].Name != "a crab" || strings.Contains(asked, "secret garden") {
		t.Fatalf("%+v, asked %s", out, asked)
	}
	// For a bot that does not exist yet.
	h.do("POST", "/api/avatar-shapes", map[string]any{"idea": "a crab", "brain": b.Brain}, 200, &out)
	h.do("POST", "/api/avatar-shapes", map[string]any{"idea": "a crab", "botId": b.ID, "from": out.Shapes[0], "change": "longer claws"}, 200, &out)
	if !strings.Contains(asked, "longer claws") {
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
	noTiles := *own.Figure
	noTiles.Tiles = nil
	for _, bad := range []domain.Avatar{{Figure: &noTiles}, {Picture: "%"}, {Picture: "aGVsbG8="}, {Picture: aPicture(200, 100)}, {Picture: aPicture(600, 600)}, {Picture: strings.Repeat("A", 90_000)}} {
		put(bad, 400)
	}
	// It travels in a bot file.
	data := h.do("POST", "/api/bots/"+b.ID+"/share", map[string]any{}, 200, nil)
	var in botfile.Import
	h.sendRaw("POST", "/api/bot-imports", "application/vnd.acorn.bot+zip", data, 201, &in)
	if y, _ := json.Marshal(in.Avatar); !bytes.Equal(x, y) {
		t.Fatalf("imported %s", y)
	}
	// A copy can be told from the first one.
	var copied domain.Bot
	h.do("POST", "/api/bots/"+b.ID+"/duplicate", map[string]any{}, 201, &copied)
	if copied.Avatar.Figure != nil || copied.Avatar.Picture != "" || copied.Avatar.Shape == "fox" {
		t.Fatalf("%+v", copied.Avatar)
	}
}
