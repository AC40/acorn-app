import AcornKit
import SwiftUI

// Small pieces every view of a meeting shares: its sign, its state in words,
// its clock, the people in it, its row.

extension Meeting {
    var shownTitle: String { title.isEmpty ? (platform.title.isEmpty ? String(localized: "Meeting") : String(localized: "\(platform.title) call")) : title }

    /// What it is doing, for a row: the server's words, or the state's.
    var stateWords: String {
        if !detail.isEmpty, state.isOpen { return detail }
        if state == .failed, let problem { return problem.message }
        return state.label
    }

    /// "Google Meet", "Slack on your Mac", "Talk".
    var place: String {
        if let app, !app.isEmpty { return app }
        switch source {
        case .room: return String(localized: "Talk")
        case .file: return String(localized: "Audio file")
        case .mac: return String(localized: "Call on the Mac")
        case .cal: return "Cal.com"
        case .bot: return platform.title
        }
    }

    /// Why a finished meeting has no words, in one line.
    var unwritten: String? {
        guard transcript.state == .failed, transcript.segments == 0, let p = transcript.problem else { return nil }
        return p.code == "voice_needs_key" ? String(localized: "Not written down: Acorn needs an ElevenLabs key") : String(localized: "Not written down: \(p.message)")
    }

    var symbol: String {
        switch source {
        case .bot, .cal: "video.fill"
        case .mac: "laptopcomputer"
        case .room: "mic.fill"
        case .file: "waveform"
        }
    }

    /// The names of the people, without the ones nobody named yet.
    var people: [String] { speakers.map { $0.isMe ? String(localized: "You") : $0.name }.filter { !$0.isEmpty } }
}

extension MeetingState {
    var label: String {
        switch self {
        case .scheduled: String(localized: "Planned")
        case .joining: String(localized: "Joining")
        case .waiting: String(localized: "Waiting to be let in")
        case .live: String(localized: "Live")
        case .paused: String(localized: "Paused")
        case .processing: String(localized: "Writing it down")
        case .done: String(localized: "Done")
        case .failed: String(localized: "Did not work")
        case .cancelled: String(localized: "Canceled")
        }
    }

    var tint: Color {
        switch self {
        case .live: AcornColor.rust
        case .joining, .processing: AcornColor.accent
        case .waiting, .paused: AcornColor.amber
        case .scheduled: AcornColor.sky
        case .done: AcornColor.plum
        case .failed: AcornColor.rust
        case .cancelled: AcornColor.inkTertiary
        }
    }

    /// Something is under way that the user does not do.
    var turns: Bool { self == .joining || self == .processing }
}

/// The sign of a meeting: how it was taken, or a ring while it works.
struct MeetingIcon: View {
    var meeting: Meeting
    var size: CGFloat = 30

    var body: some View {
        let state = meeting.state
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.27, style: .continuous).fill(state.tint.opacity(0.13))
            if state.turns {
                SpinnerRing(color: state.tint, size: size * 0.46)
            } else {
                Image(systemName: state == .failed ? "exclamationmark" : state == .waiting ? "door.left.hand.closed" : meeting.symbol)
                    .font(.system(size: size * 0.42, weight: .semibold)).foregroundStyle(state.tint)
                    .transition(.pop)
            }
        }
        .frame(width: textScaled(size), height: textScaled(size))
        .animation(Motion.quick, value: state)
        .accessibilityHidden(true)
    }
}

/// A dot for "live". It pulses while people speak, and rests in a pause.
struct LiveDot: View {
    var state: MeetingState
    var body: some View {
        if state == .live {
            PulsingDot(color: state.tint, size: 7)
        } else {
            Circle().fill(state.tint).frame(width: 7, height: 7).accessibilityHidden(true)
        }
    }
}

/// The running time of a call, or how long it was.
struct MeetingClock: View {
    var meeting: Meeting
    @Environment(AppModel.self) private var app: AppModel?

    var body: some View {
        if meeting.state == .live {
            TimelineView(.periodic(from: .now, by: 1)) { t in
                // The recorder of this device knows it best.
                Text(MeetingTime.clock(app?.recordings.elapsed(of: meeting.id) ?? meeting.elapsed(at: t.date))).monospacedDigit()
            }
        } else {
            Text(MeetingTime.clock(ms: meeting.durationMs)).monospacedDigit()
        }
    }
}

/// The colors of speakers, in the order they came into the call.
enum SpeakerColor {
    private static let all: [Color] = [AcornColor.sky, AcornColor.moss, AcornColor.plum, AcornColor.amber, AcornColor.rust]

    static func of(_ id: String, in speakers: [MeetingSpeaker]) -> Color {
        // The user is always in the accent, whoever spoke first.
        if speakers.first(where: { $0.id == id })?.isMe == true { return AcornColor.accent }
        guard let i = speakers.filter({ !$0.isMe }).firstIndex(where: { $0.id == id }) else { return AcornColor.inkSecondary }
        return all[i % all.count]
    }
}

extension MeetingSpeaker {
    var shownName: String { isMe ? String(localized: "You") : (name.isEmpty ? String(localized: "Speaker") : name) }

    /// "AB" of "Ada Berg".
    var initials: String {
        let words = shownName.split(whereSeparator: { !$0.isLetter && !$0.isNumber })
        return words.prefix(2).compactMap(\.first).map(String.init).joined().uppercased()
    }
}

/// The letters of a person on a soft disc.
struct SpeakerFace: View {
    var speaker: MeetingSpeaker
    var color: Color
    var size: CGFloat = 26

    var body: some View {
        Text(speaker.initials).font(.system(size: size * 0.4, weight: .semibold, design: .rounded)).foregroundStyle(color)
            .frame(width: textScaled(size), height: textScaled(size))
            .background(color.opacity(0.15), in: Circle())
            .accessibilityHidden(true)
    }
}

extension View {
    /// So many lines, and more with very large text, where a line holds two words.
    func roomyLines(_ n: Int) -> some View { modifier(RoomyLines(lines: n)) }
}

private struct RoomyLines: ViewModifier {
    var lines: Int
    @Environment(\.dynamicTypeSize) private var typeSize
    func body(content: Content) -> some View { content.lineLimit(typeSize.isAccessibilitySize ? lines + 3 : lines).multilineTextAlignment(.leading) }
}

/// One meeting in a list.
struct MeetingRow: View {
    var meeting: Meeting
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        // Very large words need the whole width: what stands beside them goes below.
        let big = typeSize.isAccessibilitySize
        HStack(alignment: .top, spacing: 12) {
            MeetingIcon(meeting: meeting)
            VStack(alignment: .leading, spacing: 2) {
                Text(meeting.shownTitle).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink).roomyLines(1)
                Text(facts).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).roomyLines(1)
                if let line {
                    Text(line).font(.acornCaption).foregroundStyle(meeting.state == .failed ? AcornColor.rust : AcornColor.inkSecondary)
                        .roomyLines(2)
                        .padding(.top, 1)
                }
                if big { openActions }
            }
            Spacer(minLength: 8)
            if !big { openActions }
            RowChevron().padding(.top, 5)
        }
        .groupRow(vertical: 10)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var openActions: some View {
        if meeting.openActions > 0 {
            Label("\(meeting.openActions)", systemImage: "checklist").font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                .labelStyle(.titleAndIcon).padding(.top, 1)
                .accessibilityLabel(meeting.openActions == 1 ? "1 open action" : "\(meeting.openActions) open actions")
        }
    }

    private var facts: String {
        var parts = [meeting.date.formatted(date: .omitted, time: .shortened)]
        if meeting.durationMs > 0, !meeting.state.isNow { parts.append(MeetingTime.length(ms: meeting.durationMs)) }
        if !meeting.place.isEmpty { parts.append(meeting.place) }
        let people = meeting.people
        if !people.isEmpty { parts.append(people.count > 3 ? String(localized: "\(people.count) people") : people.formatted(.list(type: .and, width: .narrow))) }
        return parts.joined(separator: " · ")
    }

    private var line: String? {
        switch meeting.state {
        case .done:
            if !meeting.notes.summary.isEmpty { return meeting.notes.summary.replacingOccurrences(of: "\n", with: " ") }
            if meeting.notes.state == .writing { return String(localized: "Writing the notes") }
            return meeting.unwritten
        case .failed: return meeting.problem?.message ?? String(localized: "It did not work")
        case .processing: return meeting.stateWords
        case .cancelled: return String(localized: "Canceled")
        default: return nil
        }
    }
}

/// Which bot, as a small menu.
struct MeetingBotMenu: View {
    var title: String
    /// Nil until the user picks one: then the `fallback` does it, or the bot for meetings.
    @Binding var botId: String?
    var fallback: String?
    @Environment(AcornStore.self) private var store

    var body: some View {
        let bot = store.bot(botId) ?? store.bot(fallback) ?? store.bot(store.notesBotId)
        Menu {
            Picker(title, selection: Binding(get: { bot?.id ?? "" }, set: { botId = $0 })) {
                ForEach(store.bots) { b in Text(b.name).tag(b.id) }
            }
            .pickerStyle(.inline).labelsHidden()
        } label: {
            HStack(spacing: 6) {
                if let bot { BlobView(avatar: bot.avatar, animated: false).frame(width: 18, height: 18) }
                Text(bot?.name ?? String(localized: "Bot")).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                PopUpChevron()
            }
            .contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden)
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityLabel(title)
        .accessibilityValue(bot?.name ?? "")
    }
}

extension AcornStore {
    /// The bot that takes notes when nobody says which.
    var notesBotId: String { bot(meetings.setup?.settings.botId)?.id ?? bots.first?.id ?? "" }
}

/// Text with what was searched for marked.
enum MeetingMarks {
    static func text(_ parts: [(text: String, isMatch: Bool)]) -> AttributedString {
        parts.reduce(into: AttributedString()) { all, p in
            var piece = AttributedString(p.text)
            if p.isMatch {
                piece.foregroundColor = AcornColor.ink
                piece.backgroundColor = AcornColor.accent.opacity(0.22)
            }
            all += piece
        }
    }

    static func ranges(of query: String, in text: String) -> [Range<String.Index>] {
        guard !query.isEmpty else { return [] }
        var out: [Range<String.Index>] = [], from = text.startIndex
        while from < text.endIndex, let r = text.range(of: query, options: [.caseInsensitive, .diacriticInsensitive], range: from..<text.endIndex) {
            out.append(r)
            from = r.upperBound > r.lowerBound ? r.upperBound : text.endIndex
        }
        return out
    }

    static func text(_ text: String, find query: String, strong: Bool) -> AttributedString {
        var out = AttributedString(text)
        for r in ranges(of: query, in: text) {
            guard let a = Range(r, in: out) else { continue }
            out[a].backgroundColor = AcornColor.accent.opacity(strong ? 0.45 : 0.2)
        }
        return out
    }
}
