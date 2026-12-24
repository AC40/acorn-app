import Testing
@testable import AcornVoice

/// Live captions arrive as LiveKit text streams (`lk.transcription`): one
/// segment of speech can come in several streams (interim, then final), and
/// each stream sends its text in chunks.
@Suite("Live captions")
struct TranscriptAssemblerTests {
    @Test func chunksOfOneStreamAddUp() {
        var t = TranscriptAssembler()
        #expect(t.add("Hello", segment: "s1", stream: "a", from: "agent", isFinal: false).text == "Hello")
        #expect(t.add(" there", segment: "s1", stream: "a", from: "agent", isFinal: false).text == "Hello there")
        #expect(t.add(".", segment: "s1", stream: "a", from: "agent", isFinal: true).text == "Hello there.")
    }

    @Test func aNewStreamForTheSameSegmentReplacesTheText() {
        var t = TranscriptAssembler()
        _ = t.add("tell me about the", segment: "s1", stream: "interim-1", from: "user", isFinal: false)
        let u = t.add("Tell me about the ocean.", segment: "s1", stream: "final", from: "user", isFinal: true)
        #expect(u == .init(segment: "s1", text: "Tell me about the ocean."))
    }

    @Test func speakersDoNotMix() {
        var t = TranscriptAssembler()
        _ = t.add("Hi", segment: "u1", stream: "a", from: "user", isFinal: false)
        _ = t.add("Hello", segment: "b1", stream: "b", from: "agent", isFinal: false)
        #expect(t.add(" Acorn", segment: "u1", stream: "a", from: "user", isFinal: false).text == "Hi Acorn")
        #expect(t.add("!", segment: "b1", stream: "b", from: "agent", isFinal: false).text == "Hello!")
    }

    @Test func aNewSegmentStartsAfresh() {
        var t = TranscriptAssembler()
        _ = t.add("First sentence.", segment: "s1", stream: "a", from: "agent", isFinal: true)
        #expect(t.add("Second", segment: "s2", stream: "b", from: "agent", isFinal: false).text == "Second")
    }
}
