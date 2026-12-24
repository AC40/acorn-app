import AcornKit
import SwiftUI

/// What was written about a meeting: who was there, the summary, the actions,
/// the chapters and the notes.
struct MeetingNotesView: View {
    var meeting: Meeting
    var bottom: CGFloat = 0
    /// Shows a moment in the transcript.
    var show: (Int) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var sheet: NotesSheet?

    enum NotesSheet: Identifiable {
        case summary, notes, rewrite, speaker(String)
        var id: String {
            switch self {
            case .summary: "summary"
            case .notes: "notes"
            case .rewrite: "rewrite"
            case .speaker(let s): "speaker" + s
            }
        }
    }

    private var writer: String { store.bot(meeting.botId)?.name ?? "The bot" }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 24) {
                MeetingHead(meeting: meeting) { sheet = .speaker($0) }
                stateCard
                if !meeting.notes.summary.isEmpty { summary }
                if hasNotes || !meeting.notes.actions.isEmpty { ActionsPart(meeting: meeting) }
                if !meeting.notes.chapters.isEmpty { chapters }
                notes
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.top, PlatformTouch.isTouch ? 8 : 18).padding(.bottom, 24 + bottom)
            .frame(maxWidth: 760, alignment: .leading)
            .frame(maxWidth: .infinity)
            .animation(Motion.gentle(Motion.standard), value: meeting.notes.state)
            .animation(Motion.gentle(Motion.standard), value: meeting.state)
        }
        .scrollDismissesKeyboard(.interactively)
        .sheet(item: $sheet) { s in
            Group {
                switch s {
                case .summary: NotesEditor(title: "Edit the Summary", text: meeting.notes.summary) { t in store.attempt { try await $0.meetings.saveSummary(meeting.id, t) } }
                case .notes: NotesEditor(title: "Edit the Notes", text: store.meetings.markdown(of: meeting.id) ?? "", note: "You can use Markdown.") { t in store.attempt { try await $0.meetings.saveNotes(meeting.id, markdown: t) } }
                case .rewrite: RewriteSheet(meeting: meeting)
                case .speaker(let id): SpeakerSheet(meetingId: meeting.id, speakerId: id)
                }
            }
            .environment(store).environment(app)
        }
        .accessibilityIdentifier("meeting.notes")
    }

    private var hasNotes: Bool { meeting.notes.state == .ready }

    // MARK: What it does now, or what went wrong

    @ViewBuilder private var stateCard: some View {
        if meeting.state == .failed || meeting.state == .cancelled {
            if let p = meeting.problem {
                ErrorMessageView(p.error, retry: p.canRetry ? { store.attempt { try await $0.meetings.retry(meeting.id) } } : nil)
            } else {
                Text(meeting.state == .cancelled ? "This meeting was canceled." : "This meeting did not work.").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
            }
        } else if meeting.state == .processing || meeting.transcript.state == .working {
            VStack(alignment: .leading, spacing: 12) {
                StepLine(steps: ["Sound", "Transcript", "Notes"], current: meeting.transcript.state == .final ? 2 : meeting.audio == nil ? 0 : 1, tint: AcornColor.accent)
                Text(meeting.detail.isEmpty ? "A long meeting takes some minutes. You can go on with something else." : meeting.detail)
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            .padding(14).frame(maxWidth: .infinity, alignment: .leading).acornSurface()
            .transition(.swap)
        } else if meeting.transcript.problem?.code == "voice_needs_key", store.meetings.setup?.transcriber.state == .needsKey {
            HintRow(symbol: "key", title: "Not written down yet", message: "Its sound is saved. To write it down, Acorn needs an ElevenLabs key.", action: "Add Key…", tint: AcornColor.amber) {
                app.openMeetingSettings("Transcript and notes")
            }
        } else if let p = meeting.transcript.problem {
            ErrorMessageView(p.error, retry: p.canRetry ? { store.attempt { try await $0.meetings.transcribe(meeting.id) } } : nil)
        }
        if meeting.notes.state == .failed, let p = meeting.notes.problem {
            ErrorMessageView(p.error, retry: p.canRetry ? { store.attempt { try await $0.meetings.writeNotes(meeting.id) } } : nil)
        }
        if meeting.notes.state == .writing, meeting.state != .processing {
            HStack(spacing: 10) {
                TypingDots()
                Text("\(writer) is writing the notes").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            .transition(.swap)
        }
    }

    // MARK: Parts

    private var summary: some View {
        NotesPart("Summary", edit: { sheet = .summary }) {
            Text(LocalizedStringKey(meeting.notes.summary)).font(.acornMessage).foregroundStyle(AcornColor.ink).lineSpacing(3)
                .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
        }
    }

    private var chapters: some View {
        NotesPart("Chapters") {
            VStack(spacing: 0) {
                ForEach(Array(meeting.notes.chapters.enumerated()), id: \.offset) { i, c in
                    if i > 0 { RowDivider(inset: 12) }
                    Button { show(c.atMs) } label: {
                        HStack(spacing: 12) {
                            Text(MeetingTime.clock(ms: c.atMs)).font(.acornCallout).monospacedDigit().foregroundStyle(AcornColor.accent).frame(minWidth: textScaled(44), alignment: .trailing)
                            Text(c.title).font(.acornBody).foregroundStyle(AcornColor.ink).multilineTextAlignment(.leading)
                            Spacer(minLength: 0)
                        }
                        .padding(.horizontal, 12).padding(.vertical, 9).contentShape(Rectangle())
                    }
                    .buttonStyle(.acornRow)
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("\(c.title), at \(MeetingTime.spoken(ms: c.atMs))")
                }
            }
            .acornSurface()
        }
    }

    @ViewBuilder private var notes: some View {
        let text = store.meetings.markdown(of: meeting.id) ?? meeting.notes.markdown
        if hasNotes || !text.isEmpty {
            NotesPart("Notes", edit: { sheet = .notes }, again: { sheet = .rewrite }) {
                if !text.isEmpty {
                    MarkdownView(text).environment(\.markdownDocument, true).textSelection(.enabled)
                } else if store.meetings.isStale(meeting) {
                    SkeletonRows(count: 3, avatar: false)
                } else {
                    Text("Nothing written. Edit it, or let \(writer) write it again.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
                }
            }
        } else if meeting.notes.state == .none, meeting.state == .done, meeting.transcript.segments > 0 {
            HintRow(symbol: "text.badge.checkmark", title: "No notes yet", message: "\(writer) can write a summary, the actions and the chapters from the transcript.", action: "Write Notes", tint: AcornColor.accent) {
                store.attempt { try await $0.meetings.writeNotes(meeting.id) }
            }
        } else if meeting.state == .done, meeting.notes.state == .none, meeting.notes.summary.isEmpty, meeting.notes.actions.isEmpty {
            EmptyStateView(symbol: "doc.text", title: "No notes", message: "Nobody spoke in this meeting, or the sound had no words in it.").frame(minHeight: 260)
        }
    }
}

/// A part of the notes with its title and its buttons.
private struct NotesPart<Content: View>: View {
    var title: String
    var edit: (() -> Void)?
    var again: (() -> Void)?
    var content: Content

    init(_ title: String, edit: (() -> Void)? = nil, again: (() -> Void)? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.edit = edit
        self.again = again
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 4) {
                Text(title).acornSectionLabel().accessibilityAddTraits(.isHeader)
                Spacer()
                if let again {
                    Button(action: again) { Image(systemName: "arrow.triangle.2.circlepath") }.buttonStyle(.acornIcon()).help("Write again…").accessibilityLabel("Write the notes again")
                        .accessibilityIdentifier("meeting.rewrite")
                }
                if let edit {
                    Button(action: edit) { Image(systemName: "pencil") }.buttonStyle(.acornIcon()).help("Edit").accessibilityLabel("Edit the \(title.lowercased())")
                }
            }
            .frame(minHeight: 28)
            content
        }
    }
}

// MARK: - Title and people

/// The title (a click edits it), the day and the length, the people.
struct MeetingHead: View {
    var meeting: Meeting
    var speaker: (String) -> Void
    @Environment(AcornStore.self) private var store
    @State private var title = ""
    @State private var edits = false
    @FocusState private var focused: Bool
    @ScaledMetric(relativeTo: .title2) private var titleSize: CGFloat = 24

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ZStack(alignment: .leading) {
                if edits {
                    TextField("Title", text: $title, axis: .vertical).textFieldStyle(.plain).lineLimit(1...3).focused($focused)
                        .onSubmit(save)
                        .onChange(of: title) { _, t in if t.contains("\n") { title = t.replacingOccurrences(of: "\n", with: ""); save() } }
                        .onChange(of: focused) { _, on in if !on { save() } }
                        // Only a field that is there can take the keyboard.
                        .onAppear { focused = true }
                        #if os(macOS)
                        .onExitCommand { edits = false }
                        #endif
                        .accessibilityIdentifier("meeting.title.field")
                } else {
                    Button { title = meeting.title; edits = true } label: {
                        Text(meeting.shownTitle).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain).help("Click to rename")
                    .accessibilityHint("Rename").accessibilityAddTraits(.isHeader)
                    .accessibilityIdentifier("meeting.title")
                }
            }
            .font(.acornDisplay(titleSize)).foregroundStyle(AcornColor.ink)
            Text(facts).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            if !meeting.speakers.isEmpty {
                FlowLayout(spacing: 6) {
                    ForEach(meeting.speakers) { s in
                        Button { speaker(s.id) } label: {
                            HStack(spacing: 6) {
                                SpeakerFace(speaker: s, color: SpeakerColor.of(s.id, in: meeting.speakers), size: 20)
                                Text(s.shownName).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                            }
                            .padding(.leading, 3).padding(.trailing, 9).padding(.vertical, 3)
                            .acornPill()
                            .contentShape(Capsule())
                        }
                        .buttonStyle(.plain)
                        .help("Name, “this is me”, or the same person as another")
                        .accessibilityLabel(s.shownName).accessibilityHint("Change who this is")
                    }
                }
                .padding(.top, 2)
            }
        }
    }

    private var facts: String {
        var parts = [meeting.date.dayName + ", " + meeting.date.formatted(date: .omitted, time: .shortened)]
        if meeting.durationMs > 0, !meeting.state.isNow { parts.append(MeetingTime.length(ms: meeting.durationMs)) }
        if !meeting.place.isEmpty { parts.append(meeting.place) }
        if let bot = store.bot(meeting.botId) { parts.append("Notes by \(bot.name)") }
        return parts.joined(separator: " · ")
    }

    private func save() {
        guard edits else { return }
        edits = false
        focused = false
        let new = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !new.isEmpty, new != meeting.title else { return }
        store.attempt { try await $0.meetings.rename(meeting.id, title: new) }
    }
}

// MARK: - Actions

/// What was agreed. Tick it, change it, or let a bot do it.
private struct ActionsPart: View {
    var meeting: Meeting
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var new = ""
    @State private var editing: String?
    @State private var text = ""
    /// The Mac marks all words of a field that gets the keyboard; the next key would replace them.
    @State private var caret: TextSelection?
    @FocusState private var focus: Field?

    @ScaledMetric(relativeTo: .body) private var circle: CGFloat = 16

    /// Counts the edits. With the name of the action alone, the second edit of
    /// the same action would look like the focus it had before, and nothing would happen.
    @State private var turn = 0
    /// A field that comes can lose the focus at once and get it again: that ends no edit.
    @State private var since = Date.distantPast

    private enum Field: Hashable { case new, edit(Int) }

    var body: some View {
        NotesPart("Actions") {
            VStack(spacing: 0) {
                ForEach(meeting.notes.actions.ownFirst) { a in
                    row(a)
                    RowDivider(inset: 40)
                }
                HStack(spacing: 10) {
                    Image(systemName: "plus").font(.system(size: 12, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary).frame(width: 20).accessibilityHidden(true)
                    TextField("Add an action", text: $new).textFieldStyle(.plain).font(.acornBody).focused($focus, equals: .new).onSubmit(add)
                        .accessibilityIdentifier("meeting.action.new")
                    if !new.isEmpty { Button("Add", action: add).buttonStyle(.acornSecondary(small: true)) }
                }
                .padding(.horizontal, 10).padding(.vertical, 9)
            }
            .acornSurface()
            .animation(Motion.gentle(Motion.standard), value: meeting.notes.actions.ownFirst.map(\.id))
        }
    }

    @ViewBuilder private func row(_ a: MeetingAction) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Button { tick(a) } label: {
                Image(systemName: a.done ? "checkmark.circle.fill" : "circle").font(.system(size: circle)).foregroundStyle(a.done ? AcornColor.moss : AcornColor.inkTertiary)
                    .contentTransition(.symbolEffect(.replace)).frame(minWidth: 20).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(a.done ? "Done" : "Not done").accessibilityHint(a.text)
            if editing == a.id {
                TextField("Action", text: $text, selection: $caret, axis: .vertical).textFieldStyle(.plain).font(.acornBody).lineLimit(1...5).focused($focus, equals: .edit(turn))
                    .onSubmit { save(a) }
                    // Return on the iPhone makes a new line in a field that grows, where the
                    // cursor stands. It means "done"; only pasted lines need a space.
                    .onChange(of: text) { old, t in
                        guard t.contains("\n") else { return }
                        text = t.replacingOccurrences(of: "\n", with: t.count <= old.count + 1 ? "" : " ")
                        save(a)
                    }
                    // Only a field that is there can take the keyboard.
                    .task(id: turn) {
                        focus = .edit(turn)
                        // The iPhone may still be putting the last keyboard away.
                        for _ in 0..<5 {
                            try? await Task.sleep(for: .milliseconds(120))
                            guard !Task.isCancelled, editing == a.id, focus == nil else { return }
                            focus = .edit(turn)
                        }
                    }
                    .onDisappear { save(a) }
                    #if os(iOS)
                    .submitLabel(.done)
                    #endif
                    .onChange(of: focus) { old, now in if old == .edit(turn), now != old, Date().timeIntervalSince(since) > 0.8 { save(a) } }
                    #if os(macOS)
                    .onExitCommand { editing = nil }
                    #endif
            } else {
                VStack(alignment: .leading, spacing: 1) {
                    Text(a.text).font(.acornBody).foregroundStyle(a.done ? AcornColor.inkTertiary : AcornColor.ink).strikethrough(a.done, color: AcornColor.inkTertiary)
                        .fixedSize(horizontal: false, vertical: true)
                    let facts = [a.shownOwner, a.due].filter { !$0.isEmpty }.joined(separator: " · ")
                    if a.given, !a.done {
                        Label(facts.isEmpty ? "With a bot" : facts + " · With a bot", systemImage: "paperplane").labelStyle(TightLabel()).font(.acornCaption).foregroundStyle(AcornColor.accent)
                    } else if !facts.isEmpty { Text(facts).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
                .onTapGesture { edit(a) }
                .accessibilityElement(children: .combine)
            }
            Menu { items(a) } label: { Image(systemName: "ellipsis").font(.system(size: 13, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary).frame(width: 28, height: 24).contentShape(Rectangle()) }
                .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
                .accessibilityLabel("Actions for \(a.text)")
        }
        .padding(.leading, 10).padding(.trailing, 6).padding(.vertical, 8)
        .contextMenu { items(a) }
    }

    @ViewBuilder private func items(_ a: MeetingAction) -> some View {
        if let bot = store.bot(meeting.botId) ?? store.bots.first {
            Button(a.given ? "Give to \(bot.name) Again" : "Give to \(bot.name)", systemImage: "paperplane") { give(a, bot) }
            if store.bots.count > 1 {
                Menu("Give to Another Bot") {
                    ForEach(store.bots.filter { $0.id != bot.id }) { b in Button(b.name) { give(a, b) } }
                }
            }
            Divider()
        }
        Button("Edit", systemImage: "pencil") { edit(a) }
        Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(a.text) }
        Button("Delete", systemImage: "trash", role: .destructive) { store.attempt { try await $0.meetings.deleteAction(meeting.id, a.id) } }
    }

    private func tick(_ a: MeetingAction) {
        Haptics.tap()
        store.attempt { try await $0.meetings.setAction(meeting.id, a.id, MeetingActionPatch(done: !a.done)) }
    }

    private func edit(_ a: MeetingAction) {
        // The words of another action that is being changed are not lost.
        if let last = meeting.notes.actions.first(where: { $0.id == editing }), last.id != a.id { save(last) }
        text = a.text
        editing = a.id
        turn += 1
        since = Date()
        Task { caret = TextSelection(insertionPoint: text.endIndex) }
    }

    private func save(_ a: MeetingAction) {
        guard editing == a.id else { return }
        editing = nil
        if focus == .edit(turn) { focus = nil }
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty, t != a.text else { return }
        store.attempt { try await $0.meetings.setAction(meeting.id, a.id, MeetingActionPatch(text: t)) }
    }

    private func add() {
        let t = new.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty else { return }
        new = ""
        focus = .new
        store.attempt { s in
            do { try await s.meetings.addAction(meeting.id, t) } catch {
                // The words are not lost.
                if new.isEmpty { new = t }
                throw error
            }
        }
    }

    private func give(_ a: MeetingAction, _ bot: Bot) {
        store.attempt { s in
            try await s.meetings.give(meeting.id, a.id, to: bot.id)
            app.root.notice = AppModel.Notice(text: "\(bot.name) has it now", symbol: "paperplane.fill")
        }
    }
}

// MARK: - Sheets

private struct NotesEditor: View {
    var title: String
    @State var text: String
    var note: String?
    var save: (String) -> Void
    @State private var before = ""
    @State private var asks = false
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool

    var body: some View {
        SheetScaffold(title, size: CGSize(width: 640, height: 560), onCancel: { if text == before { dismiss() } else { asks = true } },
                      confirm: SheetConfirm("Save", disabled: text == before) { save(text); dismiss() }) {
            VStack(alignment: .leading, spacing: 8) {
                TextEditor(text: $text).font(.acornBody).foregroundStyle(AcornColor.ink).scrollContentBackground(.hidden).focused($focused)
                    .padding(10).acornSurface()
                    .accessibilityLabel(title)
                if let note { Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(.horizontal, 4) }
            }
            .padding(20)
            .background(AcornColor.canvas)
        }
        .onAppear { before = text; focused = true }
        .interactiveDismissDisabled(text != before)
        .confirmationDialog("Discard your changes?", isPresented: $asks, titleVisibility: .visible) { Button("Discard", role: .destructive) { dismiss() } }
    }
}

/// The notes once more, with a wish in the user's own words.
struct RewriteSheet: View {
    var meeting: Meeting
    @State private var wish = ""
    @State private var botId = ""
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool

    private static let ideas = ["Shorter, only the decisions", "In German", "More detail on prices and dates", "As minutes for people who were not there"]

    var body: some View {
        SheetScaffold("Write the Notes Again", size: CGSize(width: 480, height: 400), confirm: SheetConfirm("Write") {
            let w = wish.trimmingCharacters(in: .whitespacesAndNewlines)
            store.attempt { try await $0.meetings.writeNotes(meeting.id, instructions: w.isEmpty ? nil : w, botId: botId.isEmpty ? nil : botId) }
            dismiss()
        }) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    SettingsGroup(footer: meeting.notes.edited ? "Your own changes to the notes are replaced." : nil) {
                        TextField("What should be different?", text: $wish, axis: .vertical).textFieldStyle(.plain).font(.acornBody).lineLimit(3...8).focused($focused)
                            .padding(Space.m)
                        RowDivider()
                        LabeledField("Bot") { MeetingBotMenu(title: "Bot that writes", botId: Binding(get: { botId.isEmpty ? meeting.botId : botId }, set: { botId = $0 })) }
                    }
                    FlowLayout(spacing: 6) {
                        ForEach(Self.ideas, id: \.self) { i in
                            Button { wish = wish.isEmpty ? i : wish + ". " + i } label: { Chip(i) }.buttonStyle(.plain)
                        }
                    }
                }
                .padding(20)
            }
            .background(AcornColor.canvas)
        }
        .onAppear { focused = true }
        .presentationDetents([.medium, .large])
    }
}

/// The steps of something that takes a while, with the one it is at.
struct StepLine: View {
    var steps: [String]
    var current: Int
    var tint: Color
    /// The current step is a state that lasts, not work: no ring.
    var rests = false

    var body: some View {
        HStack(spacing: 0) {
            ForEach(Array(steps.enumerated()), id: \.offset) { i, s in
                if i > 0 { Capsule().fill(i <= current ? tint.opacity(0.5) : AcornColor.hairlineStrong).frame(height: 2).frame(minWidth: 10, maxWidth: 48).padding(.horizontal, 8) }
                HStack(spacing: 6) {
                    ZStack {
                        if i < current {
                            Image(systemName: "checkmark").font(.system(size: 9, weight: .heavy)).foregroundStyle(tint).transition(.pop)
                        } else if i == current, !rests {
                            SpinnerRing(color: tint, size: 12).transition(.pop)
                        } else {
                            Circle().fill(i == current ? tint : AcornColor.hairlineStrong).frame(width: 7, height: 7).transition(.pop)
                        }
                    }
                    .frame(width: 14, height: 14)
                    Text(s).font(.acornCallout.weight(i == current ? .semibold : .regular)).foregroundStyle(i == current ? AcornColor.ink : AcornColor.inkTertiary)
                        .lineLimit(1).minimumScaleFactor(0.85)
                }
                .layoutPriority(1)
            }
        }
        .animation(Motion.gentle(Motion.standard), value: current)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Step \(min(current + 1, steps.count)) of \(steps.count): \(steps[min(current, steps.count - 1)])")
    }
}

/// A small symbol close to its words.
private struct TightLabel: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 4) {
            configuration.icon.imageScale(.small).accessibilityHidden(true)
            configuration.title
        }
    }
}
