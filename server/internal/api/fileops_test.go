package api_test

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestFilesMoveFolderZip(t *testing.T) {
	h := newHarness(t, nil)
	ann, ben := h.createBot("Ann", nil), h.createBot("Ben", nil)
	base := "/api/files/"
	root := "?root=bot:" + ann.ID
	for _, p := range []string{"/a.txt", "/b.txt"} {
		if _, err := h.app.Files.BotRoot(ann.Handle).Write(p, bytes.NewReader([]byte(p))); err != nil {
			t.Fatal(err)
		}
	}
	var folder struct {
		Path  string
		IsDir bool
	}
	h.do("POST", base+"folder"+root, map[string]any{"path": "/Plans"}, 201, &folder)
	if folder.Path != "/Plans" || !folder.IsDir {
		t.Fatalf("%+v", folder)
	}
	h.do("POST", base+"folder"+root, map[string]any{"path": "/Plans"}, 409, nil)
	type mv map[string]string
	var out struct{ Moved []struct{ From, To string } }
	h.do("POST", base+"move"+root, map[string]any{"moves": []mv{{"from": "/a.txt", "to": "/Plans/b.txt"}}}, 200, &out)
	var e struct {
		Error struct{ Code, Message string }
	}
	h.do("POST", base+"move"+root, map[string]any{"moves": []mv{{"from": "/b.txt", "to": "/Plans/b.txt"}}}, 409, &e)
	if e.Error.Code != "file_exists" {
		t.Fatalf("%+v", e)
	}
	h.do("POST", base+"move"+root, map[string]any{"moves": []mv{{"from": "/b.txt", "to": "/Plans/b.txt"}}, "onTaken": "keep"}, 200, &out)
	if len(out.Moved) != 1 || out.Moved[0].To != "/Plans/b 2.txt" {
		t.Fatalf("%+v", out)
	}
	h.do("POST", base+"move"+root, map[string]any{"moves": []mv{{"from": "/Plans", "to": "/Plans"}}, "toRoot": "bot:" + ben.ID}, 200, nil)
	h.do("GET", "/api/files/content?path=/Plans/b.txt&root=bot:"+ben.ID, nil, 200, nil)
	h.do("POST", base+"move"+root, map[string]any{"moves": []mv{}}, 400, nil)
	h.do("POST", base+"move"+root, map[string]any{"moves": []mv{{"from": "/shared", "to": "/x"}}}, 400, nil)
	h.do("POST", base+"move"+root, map[string]any{"moves": []mv{{"from": "/gone", "to": "/x"}}}, 404, nil)
	h.do("GET", base+"zip"+root+"&path=/gone", nil, 404, nil)

	body := h.do("GET", base+"zip?root=bot:"+ben.ID+"&path=/Plans", nil, 200, nil)
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(zr.File) != 3 {
		t.Fatalf("zip %v %d", err, len(body))
	}
}
