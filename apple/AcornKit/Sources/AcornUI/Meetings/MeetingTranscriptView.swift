import AcornKit
import SwiftUI

/// The words of a meeting, line by line. In a finished one it follows the
/// sound; in a live one it stays at the end. Both until the user scrolls away.
struct MeetingTranscriptView: View {
    var meeting: Meeting
    var lines: MeetingLines
    /// A moment to show (a search hit, a chapter).
    @Binding var target: MeetingTarget?
    /// Room for the player over the end of the list.
    var bottom: CGFloat = 0
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var rows: [Row] = []
    @State private var follows = true
    @State private var atEnd = true
    @State private var phase = ScrollPhase.idle
    @State private var query = ""
    @State private var matches: [String] = []
    @State private var match = 0
    /// The line a hit asked for; it stays marked until the user goes on.
    @State private var marked: String?
    @State private var sheet: LineSheet?
    @FocusState private var searchFocused: Bool

    struct Row: Identifiable, Equatable {
        var segment: MeetingSegment
        /// The speaker changed here, or there was a long silence.
        var opens: Bool
        var id: String { segment.id }
    }

    enum LineSheet: Identifiable {
        case correct(MeetingSegment), speaker(String)
        var id: String { switch self { case .correct(let s): s.id; case .speaker(let id): "speaker" + id } }
    }

    private var isLive: Bool { meeting.state.isNow }
    private var player: MeetingPlayer { app.meetingPlayer }

    var body: some View {
        VStack(spacing: 0) {
            if !rows.isEmpty { searchBar }
            if rows.isEmpty { empty } else { list }
        }
        .task(id: meeting.id) { await lines.load() }
        // The words are still coming, also while no event is heard.
        .onChange(of: meeting.transcript.state) { _, s in if s == .final { Task { await lines.load() } } }
        .onChange(of: lines.version, initial: true) { rows = Self.rows(lines.segments); find() }
        .onChange(of: query) { find(); showMatch() }
        .onChange(of: app.meetingFindToken) { searchFocused = true }
        .sheet(item: $sheet) { s in
            Group {
                switch s {
                case .correct(let line): CorrectLineSheet(meeting: meeting, line: line)
                case .speaker(let id): SpeakerSheet(meetingId: meeting.id, speakerId: id)
                }
            }
            .environment(store).environment(app)
        }
    }

    static func rows(_ list: [MeetingSegment]) -> [Row] {
        var last: MeetingSegment?
        return list.map { s in
            defer { last = s }
            return Row(segment: s, opens: last.map { $0.speakerId != s.speakerId || s.startMs - $0.endMs > 45_000 } ?? true)
        }
    }

    // MARK: The list

    private var list: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(rows) { r in
                        TranscriptLine(row: r, speaker: meeting.speaker(r.segment.speakerId), color: SpeakerColor.of(r.segment.speakerId, in: meeting.speakers),
                                       query: query, isMatch: matches.indices.contains(match) && matches[match] == r.id, isMarked: marked == r.id,
                                       player: player, meetingId: meeting.id, canPlay: canPlay, act: act)
                    }
                    if isLive, meeting.state == .live {
                        TypingDots().padding(.leading, TranscriptLine.gutter).padding(.vertical, 10).id("end")
                            .accessibilityHidden(true)
                    }
                }
                .padding(.horizontal, PageMetrics.horizontal - 8)
                .padding(.top, 4).padding(.bottom, 16 + bottom)
                .frame(maxWidth: 760, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.immediately)
            .defaultScrollAnchor(isLive ? .bottom : .top, for: .initialOffset)
            .defaultScrollAnchor(isLive && follows ? .bottom : .top, for: .sizeChanges)
            .onScrollPhaseChange { _, now in
                phase = now
                if now == .interacting || now == .tracking { if isLive { follows = atEnd } else { follows = false } }
            }
            .onScrollGeometryChange(for: Bool.self) { g in
                g.contentOffset.y + g.containerSize.height >= g.contentSize.height + g.contentInsets.bottom - 40
            } action: { _, end in
                atEnd = end
                guard isLive else { return }
                if end { follows = true } else if phase == .interacting || phase == .decelerating { follows = false }
            }
            .background { LineFollower(player: player, meetingId: meeting.id) { old, new in if follows, !isLive { go(to: new, from: old, proxy) } } }
            .task(id: Wanted(target: target, loaded: !rows.isEmpty)) { showTarget(proxy) }
            .onChange(of: match) { showMatch(proxy) }
            .onChange(of: matches) { showMatch(proxy) }
            .overlay(alignment: .bottom) {
                ZStack {
                    if showsReturn {
                        Button { comeBack(proxy) } label: {
                            Label(isLive ? "To the Latest" : "Follow the Sound", systemImage: isLive ? "arrow.down" : "text.line.first.and.arrowtriangle.forward")
                                .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                                .padding(.horizontal, 14).padding(.vertical, 8)
                                .acornFloating(in: Capsule(), interactive: true)
                                .contentShape(Capsule())
                        }
                        .buttonStyle(.plain)
                        .transition(.riseFromBelow)
                    }
                }
                .padding(.bottom, 12 + bottom)
                .animation(Motion.enter, value: showsReturn)
            }
        }
        .accessibilityIdentifier("meeting.transcript")
    }

    private struct Wanted: Equatable { var target: MeetingTarget?; var loaded: Bool }

    private var canPlay: Bool { meeting.audio != nil && !isLive }
    private var showsReturn: Bool { !follows && (isLive ? !atEnd : player.isOpen(meeting.id) && player.isPlaying) }

    /// A step to the next line glides; a jump over many is at once, or the
    /// list would run through all lines between.
    private func go(to id: String, from old: String?, _ proxy: ScrollViewProxy) {
        let near = old.flatMap { o in rows.firstIndex { $0.id == o } }.flatMap { a in rows.firstIndex { $0.id == id }.map { abs($0 - a) < 8 } } ?? false
        if near { withAnimation(Motion.page) { proxy.scrollTo(id, anchor: .center) } } else { proxy.scrollTo(id, anchor: .center) }
    }

    private func comeBack(_ proxy: ScrollViewProxy) {
        follows = true
        if isLive {
            withAnimation(Motion.standard) { proxy.scrollTo(meeting.state == .live ? "end" : rows.last?.id ?? "end", anchor: .bottom) }
        } else if let line = player.line { proxy.scrollTo(line, anchor: .center) }
    }

    private func showTarget(_ proxy: ScrollViewProxy) {
        guard let t = target, t.meetingId == meeting.id, let i = MeetingLines.shown(at: t.atMs, in: lines.segments), !rows.isEmpty else { return }
        let id = lines.segments[i].id
        follows = !isLive
        marked = id
        proxy.scrollTo(id, anchor: .center)
        if canPlay { player.setPlace(meeting.id, Double(t.atMs) / 1000) }
        target = nil
        Speak.now(lines.segments[i].text)
        Task {
            // Once more when the lines around it have their real height.
            try? await Task.sleep(for: .milliseconds(80))
            proxy.scrollTo(id, anchor: .center)
        }
    }

    // MARK: What a line can do

    private func act(_ what: TranscriptLine.Act, _ s: MeetingSegment) {
        switch what {
        case .play:
            guard canPlay else { return }
            marked = nil
            follows = true
            player.play(meeting, lines: lines, api: store.api, from: Double(s.startMs) / 1000)
        case .correct: sheet = .correct(s)
        case .speaker: sheet = .speaker(s.speakerId)
        case .copyLink: Clipboard.copy("acorn://meeting/\(meeting.id)?at=\(s.startMs)")
        }
    }

    // MARK: Search

    private var searchBar: some View {
        HStack(spacing: 8) {
            SearchField(String(localized: "Search what was said"), text: $query).focused($searchFocused)
                .onSubmit { step(1) }
                .accessibilityIdentifier("meeting.search")
            if !query.isEmpty {
                Text(matches.isEmpty ? "None" : "\(match + 1) of \(matches.count)").font(.acornCaption).monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize()
                Button { step(-1) } label: { Image(systemName: "chevron.up") }.buttonStyle(.acornIcon()).disabled(matches.isEmpty).accessibilityLabel("Previous match")
                Button { step(1) } label: { Image(systemName: "chevron.down") }.buttonStyle(.acornIcon()).disabled(matches.isEmpty).accessibilityLabel("Next match")
            }
        }
        .padding(.horizontal, PageMetrics.horizontal).padding(.vertical, 8)
        .frame(maxWidth: 760).frame(maxWidth: .infinity)
    }

    private func find() {
        let q = query.trimmingCharacters(in: .whitespaces)
        let found = q.count < 2 ? [] : rows.filter { !MeetingMarks.ranges(of: q, in: $0.segment.text).isEmpty }.map(\.id)
        guard found != matches else { return }
        // New words in a live call keep the place in the matches.
        let current = matches.indices.contains(match) ? matches[match] : nil
        matches = found
        match = current.flatMap(found.firstIndex(of:)) ?? 0
    }

    private func step(_ by: Int) {
        guard !matches.isEmpty else { return }
        match = (match + by + matches.count) % matches.count
    }

    private func showMatch(_ proxy: ScrollViewProxy? = nil) {
        guard !query.isEmpty, matches.indices.contains(match) else { return }
        follows = false
        proxy?.scrollTo(matches[match], anchor: .center)
    }

    // MARK: Nothing yet

    /// This device records, and says why no lines come while it does.
    private var noLines: String? { app.recordings.current?.meetingId == meeting.id ? app.recordings.recorder?.warning : nil }

    @ViewBuilder private var empty: some View {
        Group {
            if let e = lines.error, !lines.hasLoaded {
                ErrorMessageView(e, retry: { Task { await lines.load() } }).padding(20).frame(maxHeight: .infinity, alignment: .top)
            } else if !lines.hasLoaded {
                SkeletonRows(count: 5, avatar: false).padding(.horizontal, 8).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            } else if meeting.state.isLive {
                EmptyStateView(symbol: "waveform", title: meeting.state == .paused ? String(localized: "Paused") : String(localized: "Listening"), message: noLines ?? String(localized: "What is said shows here a moment later."))
            } else if meeting.transcript.state == .working || meeting.state == .processing {
                EmptyStateView(symbol: "text.append", title: String(localized: "Writing it down"), message: String(localized: "A long meeting takes some minutes. You can go on with something else."))
            } else if let p = meeting.transcript.problem {
                ErrorMessageView(p.error, retry: p.canRetry ? { store.attempt { try await $0.meetings.transcribe(meeting.id) } } : nil)
                    .padding(20).frame(maxHeight: .infinity, alignment: .top)
            } else if !meeting.state.isOpen {
                EmptyStateView(symbol: "text.page.slash", title: String(localized: "No transcript"), message: meeting.audio == nil ? String(localized: "Nothing was heard in this meeting.") : String(localized: "The sound is here, but nobody wrote it down yet.")) {
                    if meeting.audio != nil {
                        Button("Write It Down") { store.attempt { try await $0.meetings.transcribe(meeting.id) } }.buttonStyle(.acornPrimary(small: true))
                    }
                }
            } else {
                EmptyStateView(symbol: "text.quote", title: String(localized: "Nothing said yet"), message: String(localized: "When the call begins, its words show here."))
            }
        }
        .padding(.bottom, bottom)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// Watches the spoken line for the list. In a view of its own, so that a new
/// line does not make the list compare its thousands of rows.
private struct LineFollower: View {
    var player: MeetingPlayer
    var meetingId: String
    var moved: (String?, String) -> Void

    var body: some View {
        Color.clear.onChange(of: player.isOpen(meetingId) ? player.line : nil) { old, new in if let new { moved(old, new) } }
    }
}

/// One line: its time, who speaks when that changed, the words.
struct TranscriptLine: View {
    enum Act { case play, correct, speaker, copyLink }

    var row: MeetingTranscriptView.Row
    var speaker: MeetingSpeaker?
    var color: Color
    var query: String
    var isMatch: Bool
    var isMarked: Bool
    var player: MeetingPlayer
    var meetingId: String
    var canPlay: Bool
    var act: (Act, MeetingSegment) -> Void
    @State private var hovers = false
    @Environment(\.dynamicTypeSize) private var typeSize

    static var gutter: CGFloat { textScaled(PlatformTouch.isTouch ? 52 : 56) }

    var body: some View {
        let s = row.segment
        let spoken = player.isOpen(meetingId) && player.line == s.id
        VStack(alignment: .leading, spacing: 3) {
            if row.opens {
                Button { act(.speaker, s) } label: {
                    HStack(spacing: 5) {
                        Text(speaker?.shownName ?? String(localized: "Speaker")).font(.acornCallout.weight(.semibold)).foregroundStyle(color)
                        if hovers { Image(systemName: "pencil").font(.system(size: 9, weight: .bold)).foregroundStyle(AcornColor.inkTertiary) }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .padding(.leading, wraps ? 0 : Self.gutter)
                .accessibilityLabel(speaker?.shownName ?? String(localized: "Speaker")).accessibilityHint("Change the name")
            }
            let layout = wraps ? AnyLayout(VStackLayout(alignment: .leading, spacing: 2)) : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 0))
            layout {
                Text(MeetingTime.clock(ms: s.startMs)).font(.acornCaption).monospacedDigit()
                    .foregroundStyle(spoken ? AcornColor.accent : AcornColor.inkTertiary)
                    .lineLimit(1)
                    .frame(width: wraps ? nil : Self.gutter - 10, alignment: .trailing)
                    .padding(.trailing, 10)
                    .accessibilityHidden(true)
                words.frame(maxWidth: .infinity, alignment: .leading)
            }
            .contentShape(Rectangle())
            .onTapGesture { act(.play, s) }
            .accessibilityElement(children: .combine)
            .accessibilityValue("At \(MeetingTime.spoken(ms: s.startMs))")
            .accessibilityAddTraits(canPlay ? .isButton : [])
            .accessibilityHint(canPlay ? "Plays from here" : "")
            .accessibilityAction { act(.play, s) }
        }
        .padding(.vertical, 5).padding(.trailing, PlatformTouch.isTouch ? 10 : 28)
        .background { if spoken || isMarked { RoundedRectangle(cornerRadius: Radius.s, style: .continuous).fill(AcornColor.accentSoft) } }
        .padding(.top, row.opens ? 8 : 0)
        // The way to a correction that a pointer finds; the menu has it too.
        .overlay(alignment: .topTrailing) {
            if hovers {
                Button { act(.correct, s) } label: { Image(systemName: "pencil") }.buttonStyle(.acornIcon(size: 22))
                    .help("Correct this line…").accessibilityHidden(true)
                    .padding(.top, row.opens ? 8 : 0).padding(.trailing, 2)
            }
        }
        .onHover { hovers = $0 && !PlatformTouch.isTouch }
        .contextMenu {
            if canPlay { Button("Play From Here", systemImage: "play") { act(.play, s) } }
            Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(s.text) }
            Button("Copy Link to This Moment", systemImage: "link") { act(.copyLink, s) }
            Divider()
            Button("Correct This Line…", systemImage: "pencil") { act(.correct, s) }
            Button("Who Is \(speaker?.shownName ?? String(localized: "This"))…", systemImage: "person") { act(.speaker, s) }
        }
    }

    /// With very large text the time stands above the words, or it breaks in two.
    private var wraps: Bool { typeSize.isAccessibilitySize }

    private var words: Text {
        let s = row.segment
        let text = query.count < 2 ? Text(s.text) : Text(MeetingMarks.text(s.text, find: query.trimmingCharacters(in: .whitespaces), strong: isMatch))
        // Words that can still change are lighter.
        return text.font(.acornBody).foregroundStyle(s.final ? AcornColor.ink : AcornColor.inkSecondary)
    }
}

// MARK: - Corrections

/// The words of one line, and who said them.
struct CorrectLineSheet: View {
    var meeting: Meeting
    var line: MeetingSegment
    @State private var text = ""
    @State private var speaker = ""
    @State private var saver = SheetSaver()
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool

    var body: some View {
        let clean = text.trimmingCharacters(in: .whitespacesAndNewlines)
        SheetScaffold(String(localized: "Correct This Line"), size: CGSize(width: 460, height: 320), confirm: SheetConfirm(String(localized: "Save"), disabled: saver.isSaving || clean.isEmpty || (clean == line.text && speaker == line.speakerId)) {
            saver.save(then: { dismiss() }) {
                try await store.meetings.correct(meeting.id, line, text: clean == line.text ? nil : clean, speakerId: speaker == line.speakerId ? nil : speaker)
            }
        }) {
            ScrollView {
                if let error = saver.error { ErrorMessageView(error).padding([.horizontal, .top], 20) }
                SettingsGroup(footer: String(localized: "The search and your bots use the corrected words.")) {
                    TextField("Words", text: $text, axis: .vertical).textFieldStyle(.plain).font(.acornBody).lineLimit(3...10).focused($focused)
                        .padding(Space.m)
                    RowDivider()
                    LabeledField(String(localized: "Said by")) {
                        PopUpPicker(String(localized: "Said by"), selection: $speaker) {
                            ForEach(meeting.speakers) { Text($0.shownName).tag($0.id) }
                        }
                    }
                }
                .padding(20)
            }
        }
        .onAppear { text = line.text; speaker = line.speakerId; focused = true }
        .acornPartSheet()
    }
}

/// Who a speaker is: a name, "this is me", or the same person as another one.
struct SpeakerSheet: View {
    var meetingId: String
    var speakerId: String
    @State private var name = ""
    @State private var isMe = false
    @State private var other = ""
    @State private var saver = SheetSaver()
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool

    var body: some View {
        let meeting = store.meetings.meeting(meetingId)
        let speaker = meeting?.speaker(speakerId)
        let others = meeting?.speakers.filter { $0.id != speakerId } ?? []
        SheetScaffold(String(localized: "Who Is \(speaker?.shownName ?? String(localized: "This"))?"), size: CGSize(width: 440, height: 340), confirm: SheetConfirm(String(localized: "Save"), disabled: speaker == nil || saver.isSaving, action: save)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let error = saver.error { ErrorMessageView(error) }
                    SettingsGroup {
                        LabeledField(String(localized: "Name")) { TextField("Name", text: $name).textFieldStyle(.plain).font(.acornBody).focused($focused).onSubmit(save) }
                        RowDivider()
                        SettingsRow(title: String(localized: "This is me")) { Toggle("This is me", isOn: $isMe).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss) }
                    }
                    .disabled(!other.isEmpty).opacity(other.isEmpty ? 1 : 0.5)
                    if !others.isEmpty {
                        SettingsGroup(footer: String(localized: "All lines go to that person. Use it when one voice was taken for two.")) {
                            SettingsRow(title: String(localized: "Same person as")) {
                                PopUpPicker(String(localized: "Same person as"), selection: $other) {
                                    Text("Nobody").tag("")
                                    ForEach(others) { Text($0.shownName).tag($0.id) }
                                }
                            }
                        }
                    }
                }
                .padding(20)
            }
        }
        .onAppear { name = speaker?.name ?? ""; isMe = speaker?.isMe ?? false; focused = true }
        .acornPartSheet()
    }

    private func save() {
        guard let old = store.meetings.meeting(meetingId)?.speaker(speakerId) else { return }
        let new = name.trimmingCharacters(in: .whitespaces), me = isMe, into = other
        saver.save(then: { dismiss() }) {
            if !into.isEmpty { try await store.meetings.merge(meetingId, speakerId, into: into); return }
            if !new.isEmpty, new != old.name { try await store.meetings.setSpeaker(meetingId, speakerId, name: new) }
            if me != old.isMe { try await store.meetings.setMe(meetingId, speakerId, me) }
        }
    }
}
