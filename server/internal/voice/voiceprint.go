package voice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"acorn/internal/httpx"
)

const (
	voiceModelURL = "https://github.com/k2-fsa/sherpa-onnx/releases/download/speaker-recongition-models/3dspeaker_speech_campplus_sv_zh_en_16k-common_advanced.onnx"
	voiceModelSum = "53cab20ba8f2eb2f6e2d89ecc18e88ef3222169b61b4419cbc13666744a4574b"
)

const printKey = "voice_print"

type printNumbers []float32

func (printNumbers) String() string { return "voice print" }

func (printNumbers) GoString() string { return "voice print" }

func (n printNumbers) LogValue() slog.Value { return slog.StringValue(n.String()) }

type voicePrint struct {
	Model string       `json:"model"`
	Print printNumbers `json:"print"`
	At    time.Time    `json:"at"`
}

type WorkerPrint struct {
	Model string       `json:"model"`
	Print printNumbers `json:"print"`
}

type PrintInfo struct {
	Taught bool       `json:"taught"`
	At     *time.Time `json:"at"`
}

type Learner interface {
	Model(ctx context.Context, download bool) (string, error)
	Learn(ctx context.Context, model string, sound []byte) (Learned, error)
}

type Learned struct {
	Print   printNumbers `json:"print"`
	Seconds float64      `json:"seconds"`
	Error   string       `json:"error"`
}

func (s *Service) print(ctx context.Context) (voicePrint, bool) {
	raw, err := s.d.Store.OpenSetting(ctx, printKey)
	if err != nil {
		s.d.Log.Warn("voice: the voice print cannot be read", "err", err)
	}
	var p voicePrint
	if err != nil || raw == "" || json.Unmarshal([]byte(raw), &p) != nil {
		return voicePrint{}, false
	}
	return p, p.Model == voiceModelSum && len(p.Print) > 0
}

func (s *Service) PrintInfo(ctx context.Context) PrintInfo {
	p, ok := s.print(ctx)
	if !ok {
		return PrintInfo{}
	}
	return PrintInfo{Taught: true, At: &p.At}
}

const TeachLimit = 5 * time.Minute

func (s *Service) TeachVoice(ctx context.Context, sound []byte) (PrintInfo, error) {
	if s.d.Learner == nil {
		return PrintInfo{}, httpx.Err(409, "voice_print_unavailable", "This server cannot learn your voice.", "Voice mode runs somewhere else.")
	}
	ctx, cancel := context.WithTimeout(ctx, TeachLimit)
	defer cancel()
	model, err := s.d.Learner.Model(ctx, true)
	if err != nil {
		return PrintInfo{}, printErr(err)
	}
	got, err := s.d.Learner.Learn(ctx, model, sound)
	if err != nil {
		return PrintInfo{}, printErr(err)
	}
	switch got.Error {
	case "":
	case "short":
		return PrintInfo{}, httpx.Err(422, "voice_print_short", fmt.Sprintf("That was too little speech: %.0f seconds.", got.Seconds), "Speak for about 20 seconds without long breaks.")
	case "mixed":
		return PrintInfo{}, httpx.Err(422, "voice_print_mixed", "This did not sound like one voice all the time.", "Try again in a quiet place, alone.")
	default:
		return PrintInfo{}, httpx.Err(422, "voice_print_unreadable", "The recording could not be read.", "Try again.")
	}
	if len(got.Print) == 0 {
		return PrintInfo{}, printErr(errors.New("no voice print came back"))
	}
	raw, _ := json.Marshal(voicePrint{Model: voiceModelSum, Print: got.Print, At: time.Now().UTC()})
	if err := s.d.Store.SealSetting(ctx, printKey, string(raw)); err != nil {
		return PrintInfo{}, err
	}
	return s.PrintInfo(ctx), nil
}

func printErr(err error) error {
	var ve *httpx.Error
	if errors.As(err, &ve) {
		return ve
	}
	return httpx.Err(500, "voice_print_failed", "Your voice could not be learned.", err.Error())
}

func (s *Service) ForgetVoice(ctx context.Context) error {
	return s.d.Store.SealSetting(ctx, printKey, "")
}

func (s *Service) workerPrint(ctx context.Context) *WorkerPrint {
	p, ok := s.print(ctx)
	if !ok || s.d.Learner == nil {
		return nil
	}
	model, err := s.d.Learner.Model(ctx, false)
	if err != nil || model == "" {
		s.beside("the model that tells voices apart is missing", func(ctx context.Context) error {
			_, err := s.d.Learner.Model(ctx, true)
			return err
		})
		return nil
	}
	return &WorkerPrint{Model: model, Print: p.Print}
}

type venvLearner struct {
	sup *Supervisor
	mu  sync.Mutex
}

func (l *venvLearner) Model(ctx context.Context, download bool) (string, error) {
	path := filepath.Join(l.sup.dir, "voices-"+voiceModelSum[:12]+".onnx")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if !download {
		return "", nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	raw, err := fetch(ctx, voiceModelURL, 64<<20)
	if err != nil {
		return "", httpx.Err(502, "voice_print_download", "The program that tells voices apart could not be downloaded.", err.Error())
	}
	if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != voiceModelSum {
		return "", errors.New("the download does not match its checksum")
	}
	return path, writeWhole(path, 0o600, bytes.NewReader(raw))
}

func (l *venvLearner) Learn(ctx context.Context, model string, sound []byte) (Learned, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sup.mu.Lock()
	ready := l.sup.ready
	l.sup.mu.Unlock()
	if !ready {
		return Learned{}, httpx.Err(409, "voice_setting_up", "Voice mode is not set up yet.", "Set up calls first, then teach your voice.")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, l.sup.venvPython(), filepath.Join(l.sup.dir, "agent", "who.py"), model)
	c.Dir = filepath.Join(l.sup.dir, "agent")
	c.Stdin = bytes.NewReader(sound)
	tail := &tailWriter{max: 2000}
	c.Stderr = tail
	out, err := c.Output()
	if err != nil {
		return Learned{}, tail.explain(err)
	}
	var got Learned
	err = json.Unmarshal(out, &got)
	return got, err
}
