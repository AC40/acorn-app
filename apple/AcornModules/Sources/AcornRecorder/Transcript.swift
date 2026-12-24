import Foundation

/// A word with its place in the recording, in seconds.
struct HeardWord: Equatable, Sendable {
    /// As the recognition wrote it, with its spaces.
    var raw: String
    var start: Double
    var end: Double

    /// For comparing: only letters and numbers, small.
    var plain: String { String(raw.lowercased().unicodeScalars.filter { CharacterSet.alphanumerics.contains($0) }) }
}

/// Finds in the words of the microphone what it heard from the loudspeakers.
///
/// Such words are the same as in the sound of the call and come at the same
/// moment (a little later: the way through the air and the devices). When
/// somebody repeats what was said, the words come at least a second later.
enum EchoFilter {
    static let early = 0.35
    static let late = 0.9

    static func clean(_ me: [HeardWord], others: [HeardWord]) -> [HeardWord] {
        guard let first = me.first, let last = me.last else { return me }
        let near = others.filter { $0.start > first.start - 2 && $0.start < last.end + 2 }
        if near.isEmpty { return me }
        let a = me.map(\.plain), b = near.map(\.plain)
        // The longest common row of words, only between words of the same moment.
        var best = [[Int]](repeating: [Int](repeating: 0, count: b.count + 1), count: a.count + 1)
        func same(_ i: Int, _ j: Int) -> Bool {
            let d = me[i].start - near[j].start
            return d > -early && d < late && alike(a[i], b[j])
        }
        for i in a.indices.reversed() {
            for j in b.indices.reversed() {
                best[i][j] = same(i, j) ? best[i + 1][j + 1] + 1 : max(best[i + 1][j], best[i][j + 1])
            }
        }
        var echo = [Bool](repeating: false, count: a.count)
        var i = 0, j = 0
        while i < a.count, j < b.count {
            if same(i, j) { echo[i] = true; i += 1; j += 1 } else if best[i + 1][j] >= best[i][j + 1] { i += 1 } else { j += 1 }
        }
        for i in a.indices where a[i].isEmpty { echo[i] = i > 0 && echo[i - 1] }
        // One or two misheard words between echoes are echoes too, when the
        // others spoke at that moment.
        var from: Int?
        for i in a.indices where echo[i] {
            if let f = from, i - f > 1, i - f <= 3, (f + 1..<i).allSatisfy({ k in near.contains { $0.start < me[k].end + 0.3 && $0.end > me[k].start - late } }) {
                for k in f + 1..<i { echo[k] = true }
            }
            from = i
        }
        // A single equal word ("yes") may be chance: only a row of three, or
        // most of what was said, counts.
        let share = Double(echo.filter { $0 }.count) / Double(a.count)
        if share >= 0.7 { return [] }
        var out: [HeardWord] = []
        var k = 0
        while k < a.count {
            var n = k
            while n < a.count, echo[n] == echo[k] { n += 1 }
            if !echo[k] || n - k < 3 { out.append(contentsOf: me[k..<n]) }
            k = n
        }
        return out
    }

    /// Equal, or nearly for longer words: the echo is heard worse.
    static func alike(_ a: String, _ b: String) -> Bool {
        if a == b { return !a.isEmpty }
        let x = Array(a), y = Array(b)
        guard x.count >= 4, y.count >= 4, abs(x.count - y.count) <= 2 else { return false }
        var row = Array(0...y.count)
        for i in x.indices {
            var corner = row[0]
            row[0] = i + 1
            for j in y.indices {
                let v = min(row[j] + 1, row[j + 1] + 1, corner + (x[i] == y[j] ? 0 : 1))
                corner = row[j + 1]
                row[j + 1] = v
            }
        }
        return row[y.count] * 3 <= max(x.count, y.count)
    }
}

/// Makes lines from what the recognition heard on each track.
struct TranscriptBuilder {
    /// A final piece of the microphone waits at most so long for the words of
    /// the others at that moment.
    static let wait = 15.0
    /// Changes of a line that is not final come at most so often.
    static let pace = 0.4

    /// In a room there is one track; nothing is compared.
    let room: Bool
    private var number: [TranscriptSegment.Speaker: Int] = [:]
    private var shown: [TranscriptSegment.Speaker: (text: String, at: Double)] = [:]
    private var othersWords: [HeardWord] = []
    private var othersOpen: [HeardWord] = []
    /// When the others spoke: [from, to] in seconds.
    private var othersVoice: [ClosedRange<Double>] = []
    private var othersFinalTo = 0.0
    private var pending: [(words: [HeardWord], key: Int)] = []
    private var now = 0.0

    init(room: Bool) { self.room = room }

    /// The others make sound at this moment.
    mutating func othersSpeak(from: Double, to: Double) {
        if let last = othersVoice.last, from <= last.upperBound + 0.5 {
            othersVoice[othersVoice.count - 1] = last.lowerBound...max(to, last.upperBound)
        } else {
            othersVoice.append(from...to)
        }
    }

    mutating func heard(_ words: [HeardWord], final: Bool, from origin: SoundOrigin) -> [TranscriptSegment] {
        let speaker: TranscriptSegment.Speaker = room || origin == .others ? .others : .me
        if speaker == .others {
            if final {
                let key = take(.others)
                if !room {
                    othersOpen = []
                    othersWords.append(contentsOf: words)
                    if let end = words.last?.end { othersFinalTo = max(othersFinalTo, end) }
                    trim()
                }
                return line(words, .others, key, final: true) + release()
            }
            if !room { othersOpen = words }
            return open(words, .others)
        }
        if final {
            pending.append((words, take(.me)))
            return release()
        }
        // While the others speak it may be their echo: better a moment late
        // than a line that goes away again.
        guard let first = words.first, let last = words.last, !othersSpoke(first.start, last.end) else { return [] }
        return open(words, .me)
    }

    /// Time goes on, in seconds of the recording.
    mutating func tick(_ now: Double) -> [TranscriptSegment] {
        self.now = max(self.now, now)
        return pending.isEmpty ? [] : release()
    }

    mutating func finish() -> [TranscriptSegment] {
        now = .infinity
        return release()
    }

    private func othersSpoke(_ from: Double, _ to: Double) -> Bool {
        othersVoice.contains { $0.lowerBound < to + 0.3 && $0.upperBound > from - EchoFilter.late }
    }

    /// So far the words of the others must be known to compare with. Their
    /// voice counts a bit longer than they speak (`VoiceGate`).
    private func known(before to: Double) -> Double {
        min(to, (othersVoice.last { $0.lowerBound < to + 0.3 }?.upperBound ?? 0) - VoiceGate.rest)
    }

    private mutating func release() -> [TranscriptSegment] {
        var out: [TranscriptSegment] = []
        while let p = pending.first {
            let from = p.words.first?.start ?? 0, to = p.words.last?.end ?? 0
            let spoke = othersSpoke(from, to)
            if spoke, othersFinalTo < known(before: to) - 0.3, now < to + Self.wait { break }
            pending.removeFirst()
            let words = spoke ? EchoFilter.clean(p.words, others: othersWords + othersOpen) : p.words
            out += line(words, .me, p.key, final: true)
        }
        return out
    }

    private mutating func open(_ words: [HeardWord], _ speaker: TranscriptSegment.Speaker) -> [TranscriptSegment] {
        let text = Self.text(words)
        let last = shown[speaker]
        let at = words.last?.end ?? 0
        guard !text.isEmpty, text != last?.text, last == nil || abs(at - last!.at) >= Self.pace || text.count < last!.text.count else { return [] }
        shown[speaker] = (text, at)
        return line(words, speaker, number[speaker] ?? 1, final: false)
    }

    /// Closes the key of a speaker; the next piece gets a new one.
    private mutating func take(_ speaker: TranscriptSegment.Speaker) -> Int {
        let n = number[speaker] ?? 1
        number[speaker] = n + 1
        if shown[speaker] != nil { wasShown.insert("\(speaker.rawValue)-\(n)") }
        shown[speaker] = nil
        return n
    }
    private var wasShown: Set<String> = []

    private mutating func line(_ words: [HeardWord], _ speaker: TranscriptSegment.Speaker, _ n: Int, final: Bool) -> [TranscriptSegment] {
        let key = "\(speaker.rawValue)-\(n)"
        let seen = final ? wasShown.remove(key) != nil : false
        let text = Self.text(words)
        if text.isEmpty {
            return seen ? [TranscriptSegment(key: key, startMs: 0, endMs: 0, speaker: speaker, text: "", final: true)] : []
        }
        // A long rest inside a final piece: two lines.
        if final {
            for i in words.indices.dropFirst() where words[i].start - words[i - 1].end > 2 {
                return one(Array(words[..<i]), speaker, key, true) + line(Array(words[i...]), speaker, sub(n, i), final: true)
            }
        }
        return one(words, speaker, key, final)
    }

    /// A key that no other piece gets.
    private func sub(_ n: Int, _ i: Int) -> Int { n * 1000 + 1_000_000 + i }

    private func one(_ words: [HeardWord], _ speaker: TranscriptSegment.Speaker, _ key: String, _ final: Bool) -> [TranscriptSegment] {
        [TranscriptSegment(key: key, startMs: Int((words[0].start * 1000).rounded()), endMs: Int((words[words.count - 1].end * 1000).rounded()), speaker: speaker, text: Self.text(words), final: final)]
    }

    /// For tests: how much is held.
    var kept: Int { othersWords.count + othersVoice.count + pending.count + wasShown.count }

    static func text(_ words: [HeardWord]) -> String {
        words.map(\.raw).joined().trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Hours of talk must not pile up: only the last minute is compared.
    private mutating func trim() {
        let old = othersFinalTo - 60
        othersWords.removeAll { $0.end < old }
        othersVoice.removeAll { $0.upperBound < old }
    }
}

/// Hears whether somebody speaks, so that silence is not worked on.
struct VoiceGate {
    /// It stays open so long after the last sound, in seconds.
    static let rest = 1.2
    /// The background, as loudness (rms).
    private var floor = 0.003
    private(set) var isOpen = false
    private var quiet = 0

    /// One piece of 100 ms.
    mutating func hear(_ rms: Double) -> Bool {
        // Falls quickly to a quieter background, rises slowly to a louder one.
        floor = rms < floor ? floor * 0.8 + rms * 0.2 : min(0.008, floor * 1.005 + 0.000001)
        if rms > max(0.0015, floor * 2.5) { isOpen = true; quiet = 0 } else if isOpen {
            quiet += 1
            if quiet > Int(Self.rest * 10) { isOpen = false }
        }
        return isOpen
    }
}
