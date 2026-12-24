package stack

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestLiveInstall sets the real containers up. It runs only when
// ACORN_TEST_JOINER names a folder for them.
func TestLiveInstall(t *testing.T) {
	dir := os.Getenv("ACORN_TEST_JOINER")
	if dir == "" {
		t.Skip("set ACORN_TEST_JOINER to a folder to run this")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	d, err := FindDocker(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(os.Getenv("ACORN_TEST_PORT"))
	c, err := Install(ctx, d, Options{Dir: dir, Project: "acorn-joiner-test", AcornPort: port}, func(s string, f float64) { t.Logf("%3.0f%% %s", f*100, s) })
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ready at %s with %d seats", c.URL, c.Seats)
}
