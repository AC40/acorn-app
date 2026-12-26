package memory

import (
	"context"
	"path/filepath"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func TestPeopleByRelation(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := New(st, nil)
	ids := map[string]string{}
	for k, c := range map[string]string{
		"lena":  "Sister Paula has a daughter, Lena, who wants to study geology",
		"karl":  "Karl is the father of Rob (husband); he sings in a choir",
		"nora":  "Nora is the user's niece",
		"song":  "The best song of the summer is by a band from Oslo",
		"plain": "The bin goes out on Monday",
	} {
		m, err := s.Save(ctx, "", "", c, domain.SourceBot)
		if err != nil {
			t.Fatal(err)
		}
		ids[k] = m.ID
	}
	for q, want := range map[string][]string{
		"Was macht meine Nichte?": {"nora", "lena"}, // the same word first, then the step
		"Opa Hobby":               {"karl"},
		"Sohn":                    {}, // "son" is not the start of "song"
		"Monday":                  {"plain"},
	} {
		got, err := s.Search(ctx, "", q, 20)
		if err != nil {
			t.Fatal(err)
		}
		for i, w := range want {
			if len(got) <= i || got[i].ID != ids[w] {
				t.Errorf("%q: %d is not %s: %+v", q, i, w, got)
			}
		}
		if len(want) == 0 && len(got) != 0 {
			t.Errorf("%q: %+v", q, got)
		}
	}
}
