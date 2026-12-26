import Foundation
import LiveKit

/// One line of the conversation.
public struct VoiceTurn: Identifiable, Sendable, Equatable {
    public enum Role: Sendable, Equatable { case user, bot }
    public let id: String
    public var role: Role
    public var text: String

    init(id: String = UUID().uuidString, role: Role, text: String) {
        self.id = id
        self.role = role
        self.text = text
    }
}

/// What a call shows: who speaks, the words and when the bot answers. It takes
/// in what the worker reports and touches no room, so tests can check it.
struct CallTranscript {
    var state: VoiceSession.State = .idle
    /// More about the state: "Connecting…", or what the bot is doing.
    var statusDetail: String?
    /// What the user is saying now.
    var partialTranscript = ""
    /// What the bot is saying now.
    var reply: TranscriptAssembler.Update?
    var turns: [VoiceTurn] = []
    var notice: String?
    var inputMode: VoiceSession.InputMode = .handsFree
    /// The mode of this call, chosen here or by asking the bot. A new
    /// connection starts in the one of the settings and gets this one again.
    var chosenMode: VoiceSession.InputMode?
    var inConversation = false
    var nameEachTime = false
    var isTalking = false

    /// A step on the way. The bot may be there before the last one.
    mutating func prepare(_ step: String) {
        if state == .preparing { statusDetail = step }
    }

    mutating func end() {
        if state == .speaking || state == .thinking { keepReply() }
        reply = nil
        partialTranscript = ""
        isTalking = false
        statusDetail = nil
        state = .idle
    }

    mutating func choose(_ mode: VoiceSession.InputMode) {
        inputMode = mode
        chosenMode = mode
        isTalking = false
        partialTranscript = ""
    }

    /// The worker is there. It starts in the mode of the settings: the result
    /// is the mode of this call, which it has to be told.
    mutating func join(_ attributes: [String: String]) -> VoiceSession.InputMode? {
        let chosen = chosenMode
        update(attributes)
        guard let chosen else { return nil }
        inputMode = chosen
        chosenMode = chosen
        return chosen
    }

    /// All attributes of the worker (docs/PROTOCOL.md).
    mutating func update(_ attributes: [String: String]) {
        switch attributes["lk.agent.state"].flatMap(AgentState.init) {
        case .idle, .initializing: state = .preparing
        case .listening:
            // Back to listening before the last words of the reply came: the user cut it off.
            if state == .speaking || state == .thinking { keepReply(); reply = nil }
            state = .listening
        case .thinking:
            state = .thinking
            reply = nil
        case .speaking: state = .speaking
        case nil: break
        }
        func text(_ key: String) -> String? { attributes[key].flatMap { $0.isEmpty ? nil : $0 } }
        notice = text("acorn.error")
        inConversation = attributes["acorn.open"] == "1"
        nameEachTime = attributes["acorn.open"] == "never"
        if let mode = attributes["acorn.mode"].flatMap(VoiceSession.InputMode.init), mode != inputMode, !isTalking {
            inputMode = mode
            chosenMode = mode
        }
        switch state {
        // The bot can work in the background while the call goes on.
        case .thinking, .listening: statusDetail = text("acorn.activity")
        case .preparing: break
        case .idle, .speaking: statusDetail = nil
        }
    }

    mutating func hear(_ words: TranscriptAssembler.Update, fromUser: Bool, isFinal: Bool) {
        let words = TranscriptAssembler.Update(segment: words.segment, text: words.text.trimmingCharacters(in: .whitespacesAndNewlines))
        if fromUser {
            partialTranscript = isFinal ? "" : words.text
            if isFinal { keep(words, .user) }
        } else {
            reply = words
            guard isFinal else { return }
            keepReply()
            if state != .speaking, state != .thinking { reply = nil }
        }
    }

    private mutating func keepReply() {
        if let reply { keep(reply, .bot) }
    }

    /// The last words of a segment can come after it was cut off: they take
    /// the place of what was there.
    private mutating func keep(_ words: TranscriptAssembler.Update, _ role: VoiceTurn.Role) {
        guard !words.text.isEmpty else { return }
        if let i = turns.lastIndex(where: { $0.id == words.segment && $0.role == role }) {
            turns[i].text = words.text
        } else {
            turns.append(VoiceTurn(id: words.segment, role: role, text: words.text))
        }
    }
}

/// Puts LiveKit's transcript streams back together: chunks of one stream
/// append; a new stream for the same segment replaces the text (interim
/// results); a new segment from the same speaker starts fresh.
struct TranscriptAssembler {
    struct Update: Equatable {
        var segment: String
        var text: String
    }

    private struct Key: Hashable {
        var segment: String
        var speaker: String
    }

    private var texts: [Key: (stream: String, text: String)] = [:]

    mutating func add(_ chunk: String, segment: String, stream: String, from speaker: String) -> Update {
        let key = Key(segment: segment, speaker: speaker)
        var text = chunk
        if let cur = texts[key] {
            text = cur.stream == stream ? cur.text + chunk : chunk
        } else {
            texts = texts.filter { $0.key.speaker != speaker }
        }
        texts[key] = (stream, text)
        return Update(segment: segment, text: text)
    }
}
