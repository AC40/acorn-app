import Foundation
import LiveKit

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

struct CallTranscript {
    var state: VoiceSession.State = .idle
    var statusDetail: String?
    var partialTranscript = ""
    var reply: TranscriptAssembler.Update?
    var turns: [VoiceTurn] = []
    var notice: String?
    var inputMode: VoiceSession.InputMode = .handsFree
    var chosenMode: VoiceSession.InputMode?
    var inConversation = false
    var nameEachTime = false
    var isTalking = false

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

    mutating func join(_ attributes: [String: String]) -> VoiceSession.InputMode? {
        let chosen = chosenMode
        update(attributes)
        guard let chosen else { return nil }
        inputMode = chosen
        chosenMode = chosen
        return chosen
    }

    mutating func update(_ attributes: [String: String]) {
        switch attributes["lk.agent.state"].flatMap(AgentState.init) {
        case .idle, .initializing: state = .preparing
        case .listening:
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

    private mutating func keep(_ words: TranscriptAssembler.Update, _ role: VoiceTurn.Role) {
        guard !words.text.isEmpty else { return }
        if let i = turns.lastIndex(where: { $0.id == words.segment && $0.role == role }) {
            turns[i].text = words.text
        } else {
            turns.append(VoiceTurn(id: words.segment, role: role, text: words.text))
        }
    }
}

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
