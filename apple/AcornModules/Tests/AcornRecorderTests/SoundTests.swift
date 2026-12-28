import Foundation
import Testing
@testable import AcornRecorder

struct TrackTests {
    private func run(_ track: Track, _ samples: [Float], rate: Double, real: Double? = nil, from: Double = 0, piece: Int = 480, skip: ClosedRange<Double>? = nil) {
        var i = 0
        while i < samples.count {
            let n = min(piece, samples.count - i), t = from + Double(i) / (real ?? rate)
            if skip?.contains(t) != true { track.add(Sound(samples: Array(samples[i..<i + n]), rate: rate, host: nil), at: t * Track.rate) }
            i += n
        }
    }

    @Test func soundIsUntouchedWhenTheClocksAgree() {
        let t = Track(), s = sine(440, seconds: 1)
        run(t, s, rate: 48000)
        #expect(abs(t.end - 48000) < 4)
        #expect(Array(t.take(to: 40000)[1000..<30000]) == Array(s[1000..<30000]))
    }

    @Test(arguments: [16000.0, 24000, 44100, 96000]) func otherRatesKeepLengthAndPitch(_ rate: Double) {
        let t = Track()
        run(t, sine(440, seconds: 3, rate: rate), rate: rate, piece: Int(rate / 100))
        #expect(abs(t.end - 3 * 48000) < 200)
        let out = t.take(to: 120_000)
        #expect(abs(pitch(out[24000..<120_000]) - 440) < 2)
        #expect(abs(rms(out[24000..<120_000]) - 0.212) < 0.01)
    }

    @Test(arguments: [150.0, -150]) func aFastOrSlowClockStaysInStep(_ millionths: Double) {
        let t = Track(), piece = [Float](repeating: 0.1, count: 4800), real = 48000 * (1 + millionths / 1e6)
        var jumps = 0, last = 0
        for i in 0..<6000 {
            let at = Double(i * 4800) / real * 48000
            t.add(Sound(samples: piece, rate: 48000, host: nil), at: at)
            if abs(t.end - last - 4800) > 12 { jumps += 1 }
            last = t.end
            _ = t.take(to: max(0, t.end - 100))
        }
        #expect(abs(Double(t.end) - Double(6000 * 4800) / real * 48000) < 150)
        #expect(jumps == 0)
    }

    @Test func aGapIsSilenceAndWhatFollowsIsAtItsPlace() {
        let t = Track()
        run(t, [Float](repeating: 0.5, count: 48000 * 3), rate: 48000, skip: 1.0...1.499)
        #expect(abs(t.end - 48000 * 3) < 5)
        let out = t.take(to: 48000 * 3 - 10)
        #expect(rms(out[49500..<71000]) == 0)
        #expect(rms(out[73500..<140_000]) > 0.49)
        #expect(rms(out[1000..<47000]) > 0.49)
    }

    @Test func anotherMicrophoneInTheMiddle() {
        let t = Track()
        run(t, sine(440, seconds: 2), rate: 48000)
        run(t, sine(440, seconds: 2, rate: 24000), rate: 24000, from: 2.5, piece: 240)
        #expect(abs(t.end - 216_000) < 200)
        let out = t.take(to: 215_000)
        #expect(abs(pitch(out[10_000..<90_000]) - 440) < 2 && abs(pitch(out[130_000..<210_000]) - 440) < 2)
        #expect(rms(out[97_000..<119_000]) == 0)
    }

    @Test func soundThatComesTwiceIsLeftOut() {
        let t = Track(), s = [Float](repeating: 0.5, count: 48000)
        run(t, s, rate: 48000)
        run(t, s, rate: 48000, from: 0.5)
        #expect(abs(t.end - 72000) < 500)
    }

    @Test func oneOddTimeStampMovesNothing() {
        let t = Track(), s = [Float](repeating: 0.5, count: 480)
        for i in 0..<200 { t.add(Sound(samples: s, rate: 48000, host: nil), at: Double(i * 480) + (i == 100 ? 9000 : 0)) }
        #expect(abs(t.end - 96000) < 10)
    }

    @Test func aMissingDeviceIsSilence() {
        let t = Track()
        run(t, [Float](repeating: 0.5, count: 4800), rate: 48000)
        let out = t.take(to: 48000)
        #expect(out.count == 48000 && rms(out[5000...]) == 0)
        run(t, [Float](repeating: 0.5, count: 4800), rate: 48000, from: 1.2)
        let next = t.take(to: 48000 + 14400 - 10)
        #expect(rms(next[..<9500]) == 0 && rms(next[9700...]) > 0.49)
    }

    @Test func aWrongRateIsFoundOut() {
        let t = Track(), s = sine(440, seconds: 10, rate: 24000)
        for i in 0..<1000 { t.add(Sound(samples: Array(s[i * 240..<(i + 1) * 240]), rate: 48000, host: nil), at: Double(i) * 480) }
        #expect(abs(t.end - 480_000) < 600)
        let out = t.take(to: 470_000)
        #expect(abs(pitch(out[240_000..<470_000]) - 440) < 2)
    }

    @Test func aSilentChannelDoesNotMakeItQuieter() {
        var used: Set<Int> = []
        let stereo = (0..<960).map { $0 % 2 == 0 ? Float(0.5) : 0 }
        #expect(PCM.mono(stereo, frames: 480, channels: 2, used: &used) == [Float](repeating: 0.5, count: 480))
        let both = [Float](repeating: 0.5, count: 960)
        #expect(PCM.mono(both, frames: 480, channels: 2, used: &used) == [Float](repeating: 0.5, count: 480))
    }

    @Test func aQuietMicrophoneMovesTheMeterAndOpensTheTranscript() {
        var voice = QuietVoice(), gate = VoiceGate(), level = 0.0, opened = false
        let room = sine(200, seconds: 0.1, loud: 0.00007), speech = sine(200, seconds: 0.1, loud: 0.0012)
        for _ in 0..<30 {
            let heard = voice.raise(room, others: nil)
            opened = gate.hear(rms(heard)) || opened
        }
        #expect(!opened)
        for _ in 0..<10 {
            let heard = voice.raise(speech, others: nil)
            opened = gate.hear(rms(heard)) || opened
            level = Mixer.level(heard, last: 0)
        }
        #expect(opened && level > 0.4)
        #expect(Mixer.level(speech, last: 0) == 0)
    }

    @Test func aGoodMicrophoneIsLeftAsItIs() {
        var voice = QuietVoice()
        let speech = sine(200, seconds: 0.1, loud: 0.1)
        for _ in 0..<20 {
            let heard = voice.raise(speech, others: nil)
            #expect(heard == speech)
        }
    }

    @Test func aLoudWordAfterQuietOnesDoesNotDistort() {
        var voice = QuietVoice()
        for _ in 0..<20 { _ = voice.raise(sine(200, seconds: 0.1, loud: 0.001), others: nil) }
        #expect(voice.gain > 20)
        let shout = voice.raise(sine(200, seconds: 0.1, loud: 0.8), others: nil)
        #expect(shout.allSatisfy { abs($0) <= 0.95 })
    }

    @Test func theEchoOfTheOthersIsNotTakenForTheVoice() {
        var voice = QuietVoice()
        for _ in 0..<20 { _ = voice.raise(sine(200, seconds: 0.1, loud: 0.001), others: sine(300, seconds: 0.1)) }
        #expect(voice.gain == 1)
    }

    @Test func levelsAndTheMix() {
        #expect(Mixer.level([Float](repeating: 0, count: 100), last: 0) == 0)
        #expect(Mixer.level(sine(440, seconds: 0.1, loud: 0.9), last: 0) == 1)
        let quiet = Mixer.level(sine(440, seconds: 0.1, loud: 0.01), last: 0)
        #expect(quiet > 0.2 && quiet < 0.5)
        #expect(Mixer.level([0], last: 1) > 0.5)
        let loud = Mixer.mix([0.9, -0.9, 0.2], [0.9, -0.9, 0.1])
        #expect(loud[0] <= 1 && loud[0] > 0.9 && loud[1] >= -1 && abs(loud[2] - 0.3) < 1e-6)
    }
}

struct FileTests {
    @Test func packetsAreFoundUpToABrokenOne() throws {
        let e = try AACEncoder()
        let p = try e.encode(sine(440, seconds: 1)) + e.encode(nil)
        #expect(p.count >= 48)
        var d = Data()
        for x in p { d.append(ADTS.wrap(x)) }
        let found = ADTS.packets(d)
        #expect(found.map { d[$0] } == p)
        #expect(ADTS.packets(d.dropLast(3)).count == p.count - 1)
        #expect(ADTS.packets(d + Data(count: 500)).count == p.count)
        #expect(ADTS.packets(Data()).isEmpty)
    }

    @Test func theM4AStartsAtOnceAndHasTheRightSound() throws {
        let s = Scratch(), e = try AACEncoder(), sound = [Float](repeating: 0, count: 24000) + sine(440, seconds: 2.7)
        var d = Data()
        for x in try e.encode(sound) + e.encode(nil) { d.append(ADTS.wrap(x)) }
        let p = ADTS.packets(d), url = s.url.appending(path: "a.m4a")
        try M4AFile.write(packets: p, of: d, padding: Data(), count: (sound.count + e.priming + 1023) / 1024, samples: sound.count, priming: e.priming, to: url)
        let file = try Data(contentsOf: url)
        #expect(file.range(of: Data("moov".utf8))!.lowerBound < file.range(of: Data("mdat".utf8))!.lowerBound)
        let back = try read(url)
        #expect(back.count == sound.count)
        let begins = try #require(back.firstIndex { abs($0) > 0.05 })
        #expect(abs(begins - 24000) < 100)
        #expect(abs(pitch(back[30000..<150_000]) - 440) < 1)
    }
}

struct SilenceTests {
    @Test func aMissingPermissionIsToldAndASilentStartIsNot() {
        var j = SilenceJudge()
        #expect(j.judge(.init(playing: true, heard: false), permission: .denied, seconds: 0.5) == .refused)
        for _ in 0..<49 { #expect(j.judge(.init(playing: true, heard: false), permission: .unknown, seconds: 0.5) == .fine) }
        #expect(j.judge(.init(playing: true, heard: false), permission: .unknown, seconds: 0.5) == .suspicious)
        #expect(j.judge(.init(playing: true, heard: true), permission: .denied, seconds: 0.5) == .fine)
        for _ in 0..<500 { #expect(j.judge(.init(playing: false, heard: false), permission: .unknown, seconds: 0.5) == .fine) }
    }
}
