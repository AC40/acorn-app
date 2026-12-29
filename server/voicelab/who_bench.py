"""How well the worker tells voices apart (agent/who.py), with real voices.

    python server/voicelab/who_bench.py MODEL.onnx FOLDER [--room] [--calls]

FOLDER has one folder per person with recordings (.flac or .wav) anywhere below
it, for example LibriSpeech's "test-clean" (openslr.org/12, CC BY 4.0). Each
person teaches their voice with 20 seconds of the first half of their
recordings and then speaks pieces of the second half. Everybody is once the
user and otherwise another person. --room adds echo and noise to what is said
in the call, not to the lesson. Needs the package soundfile.
"""

import argparse, os, sys, time

import numpy as np

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "internal", "voice", "agent"))
import who


def voices(folder):
    import soundfile as sf

    out = {}
    for name in sorted(os.listdir(folder)):
        files = sorted(os.path.join(d, f) for d, _, fs in os.walk(os.path.join(folder, name)) for f in fs if f.endswith((".flac", ".wav")))
        if len(files) < 2:
            continue

        def read(some, seconds):
            x, n = [], 0
            for f in some:
                y, rate = sf.read(f, dtype="float32", always_2d=True)
                y = y.mean(axis=1)
                assert rate == who.RATE, f"{f} is not 16 kHz"
                x.append(who.spoken(y)); n += len(x[-1])
                if n > seconds * who.RATE: break
            return np.concatenate(x)[: seconds * who.RATE]

        half = len(files) // 2
        out[name] = read(files[:half], 20), read(files[half:][::-1], 90)
    return out


def room(x, rng, snr=15.0, echo=0.35):
    """A phone on the table of an ordinary room."""
    t = np.arange(int(echo * who.RATE)) / who.RATE
    walls = rng.normal(size=len(t)) * np.exp(-6.9 * t / echo) * 0.12
    walls[0] = 1
    y = np.convolve(x, walls)[: len(x)]
    low = np.cumsum(rng.normal(size=len(y)))
    low -= np.convolve(low, np.ones(400) / 400, "same")
    noise = low / low.std() + 0.3 * rng.normal(size=len(y))
    return (y + noise / noise.std() * y.std() * 10 ** (-snr / 20)).astype(np.float32)


def calls(model, all_, prints, rng, in_room, n=40, lines=40):
    """Made-up calls: the user and two others, lines of 1 to 6 seconds. How
    many lines got the right name, a wrong one, or none."""
    names, right, wrong, none, extra = list(all_), 0, 0, 0, 0
    for _ in range(n):
        ids = rng.choice(len(names), 3, replace=False)
        people, known = who.People(prints[ids[0]]), {}
        for _ in range(lines):
            k = int(rng.integers(3))
            x, size = all_[names[ids[k]]][1], int(rng.uniform(1, 6) * who.RATE)
            at = int(rng.integers(0, len(x) - size))
            piece = room(x[at:at + size], rng) if in_room else x[at:at + size]
            what, person = people.who(model.embed(piece), size / who.RATE)
            if what == who.UNSURE or what == who.OTHER and not person:
                none += 1
            elif what == who.OWNER:
                right, wrong = right + (k == 0), wrong + (k != 0)
            else:
                known.setdefault(person, k)
                ok = k != 0 and known[person] == k
                right, wrong = right + ok, wrong + (not ok)
        extra += len(known) > 2
    all_lines = n * lines
    print(f"{n} calls of 3 people{', in a room' if in_room else ''}: {100 * right / all_lines:.1f}% of the lines named right, {100 * wrong / all_lines:.1f}% wrong, "
          f"{100 * none / all_lines:.1f}% without a name or number; one person got two numbers in {extra} calls")


def main():
    p = argparse.ArgumentParser()
    p.add_argument("model"); p.add_argument("folder")
    p.add_argument("--room", action="store_true")
    p.add_argument("--calls", action="store_true", help="whole calls with three people, instead of pieces of each length")
    p.add_argument("--pieces", type=int, default=12, help="of each length, of each person")
    a = p.parse_args()
    model, all_, rng = who.Model(a.model), voices(a.folder), np.random.default_rng(1)
    step = 4 * who.RATE
    prints = np.stack([who.People(sum(model.embed(x[i:i + step]) for i in range(0, len(x) - step + 1, step // 2))).owner for x, _ in all_.values()])
    print(f"{len(all_)} people{', in a room' if a.room else ''}\n"
          "         |  likeness: user (1st, 5th percentile), others (95th, 99th) | user: taken for another, not sure | another: taken for the user, not sure | 'yes' refused: of the user, of another")
    if a.calls:
        return calls(model, all_, prints, rng, a.room)
    took = []
    for seconds in who.SECONDS:
        own, other = [], []
        for i, (_, x) in enumerate(all_.values()):
            n = int(seconds * who.RATE)
            for at in rng.integers(0, len(x) - n, a.pieces):
                piece = room(x[at:at + n], rng) if a.room else x[at:at + n]
                began = time.perf_counter()
                like = prints @ model.embed(piece)
                took.append((seconds, time.perf_counter() - began))
                own.append(like[i]); other += list(np.delete(like, i))
        rate = lambda likes, what: 100 * np.mean([who.judge(x, seconds) == what for x in likes])
        no = lambda likes: 100 * np.mean([who.strange(x, seconds) for x in likes])
        print(f"  {seconds:4.1f} s |  {np.percentile(own, 1):5.2f} {np.percentile(own, 5):5.2f}   {np.percentile(other, 95):5.2f} {np.percentile(other, 99):5.2f} | "
              f"{rate(own, who.OTHER):5.1f}% {rate(own, who.UNSURE):5.1f}% | {rate(other, who.OWNER):5.1f}% {rate(other, who.UNSURE):5.1f}% | {no(own):5.1f}% {no(other):5.1f}%", flush=True)
    for seconds in who.SECONDS:
        print(f"{seconds} s of speech: {1000 * np.median([t for s, t in took if s == seconds]):.0f} ms", end="  ")
    print()


if __name__ == "__main__":
    main()
