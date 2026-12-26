import AcornBlob
import AcornKit
import SwiftUI

/// One meeting: live while it goes on, then its notes, the sound and every word.
public struct MeetingView: View {
    var meetingId: String
    /// Full screen on the iPhone, opened from a card or a link: Done instead of Back.
    var standalone: Bool
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var part = Part.notes
    @State private var error: AcornError?
    @State private var gone = false
    @State private var target: MeetingTarget?
    @State private var width: CGFloat = 700
    @State private var playerHeight: CGFloat = 0
    @State private var exporting = false
    @State private var rewrites = false
    /// The keyboard is up: the player would stand on the words that are written.
    @State private var typing = false

    enum Part: String, CaseIterable {
        case notes, transcript
        var title: String { self == .notes ? String(localized: "Notes") : String(localized: "Transcript") }
    }

    /// Notes and transcript side by side need this much.
    private static let bothFit: CGFloat = 960

    public init(meetingId: String, standalone: Bool = false) {
        self.meetingId = meetingId
        self.standalone = standalone
    }

    private var meeting: Meeting? { store.meetings.meeting(meetingId) }
    private var isLive: Bool { meeting.map { $0.state.isNow || $0.state == .scheduled } ?? false }
    private var sideBySide: Bool { width >= Self.bothFit }

    public var body: some View {
        VStack(spacing: 0) {
            #if os(macOS)
            topBar
            RowDivider(inset: 0)
            #endif
            content
        }
        .background(AcornColor.page)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .task(id: meetingId) { await load() }
        // New notes: the list has no Markdown, so read them.
        .onChange(of: meeting?.notes.updatedAt) { if let m = meeting, m.notes.state == .ready, store.meetings.isStale(m) { Task { await load() } } }
        .onChange(of: store.meetings.deleted.contains(meetingId), initial: true) { _, now in gone = now }
        .onChange(of: app.meetingTarget, initial: true) { _, t in
            guard let t, t.meetingId == meetingId else { return }
            app.meetingTarget = nil
            show(t.atMs)
        }
        .onAppear { app.meetingPlayer.pageOnScreen = meetingId }
        .onDisappear { if app.meetingPlayer.pageOnScreen == meetingId { app.meetingPlayer.pageOnScreen = nil } }
        #if os(iOS)
        .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillShowNotification)) { _ in withAnimation(Motion.fade) { typing = true } }
        .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillHideNotification)) { _ in withAnimation(Motion.fade) { typing = false } }
        .navigationTitle(meeting?.shownTitle ?? String(localized: "Meeting"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if standalone { ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } } }
            if app.isWide, !standalone { ToolbarItem(placement: .topBarLeading) { Button { goBack() } label: { Image(systemName: "chevron.left") }.accessibilityLabel(backLabel) } }
            if showsParts { ToolbarItem(placement: .principal) { parts.frame(width: 210) } }
            ToolbarItem(placement: .primaryAction) { menu }
        }
        .toolbar(standalone ? .automatic : .hidden, for: .tabBar)
        #endif
        .accessibilityIdentifier("meeting.view")
    }

    // MARK: Bar

    private var showsParts: Bool { meeting != nil && !gone && !isLive && !sideBySide }

    private var parts: some View { SegmentedChoice(String(localized: "Part"), selection: $part, options: Part.allCases) { $0.title } }

    private var backLabel: String {
        switch app.pageReturn {
        case .bot(let id)?: String(localized: "Back to \(store.bot(id)?.name ?? String(localized: "the bot"))")
        case .group(let id)?: String(localized: "Back to \(store.group(id)?.name ?? String(localized: "the group"))")
        case .library(.meetings)?, nil: String(localized: "Back to Meetings")
        default: String(localized: "Back")
        }
    }

    private func goBack() {
        guard !standalone, app.isWide else { dismiss(); return }
        let to = app.pageReturn ?? .library(.meetings)
        app.pageReturn = nil
        app.selection = to
    }

    #if os(macOS)
    private var topBar: some View {
        ZStack {
            HStack(spacing: 8) {
                Button { goBack() } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "chevron.left").font(.system(size: 12, weight: .semibold))
                        // The parts stand in the middle; a narrow page has no room beside them.
                        if !showsParts || width >= 400 * TextScale.current { Text(backLabel.replacingOccurrences(of: "Back to ", with: "")).font(.acornCallout).lineLimit(1) }
                    }
                    .padding(.vertical, 4).padding(.trailing, 6).contentShape(Rectangle())
                }
                .buttonStyle(.plain).foregroundStyle(AcornColor.inkSecondary)
                .help(backLabel).accessibilityLabel(backLabel).accessibilityIdentifier("meeting.back")
                Spacer(minLength: 8)
                menu
            }
            if showsParts { parts.frame(width: 220 * max(1, TextScale.current)) }
        }
        .padding(.horizontal, 16).padding(.vertical, 8)
        .frame(minHeight: 44)
    }
    #endif

    // MARK: Content

    @ViewBuilder private var content: some View {
        if gone {
            DeletedMeetingView(meetingId: meetingId)
        } else if let meeting {
            let lines = store.meetings.transcript(meetingId)
            if isLive {
                LivePage(meeting: app.recordings.asHere(meeting), lines: lines, target: $target)
            } else {
                Group {
                    if sideBySide {
                        HStack(spacing: 0) {
                            notes(meeting).frame(maxWidth: .infinity)
                            Rectangle().fill(AcornColor.hairline).frame(width: 1)
                            transcript(meeting, lines).frame(maxWidth: .infinity)
                        }
                    } else {
                        // Both stay: a part keeps its place while the other shows.
                        ZStack {
                            notes(meeting).opacity(part == .notes ? 1 : 0).allowsHitTesting(part == .notes).accessibilityHidden(part != .notes)
                            transcript(meeting, lines).opacity(part == .transcript ? 1 : 0).allowsHitTesting(part == .transcript).accessibilityHidden(part != .transcript)
                        }
                        .animation(Motion.fade, value: part)
                    }
                }
                .onChange(of: app.meetingFindToken) { part = .transcript }
                .overlay(alignment: .bottom) {
                    if typing {
                        EmptyView()
                    } else if meeting.audio != nil {
                        PlayerBar(meeting: meeting, lines: lines)
                            .frame(maxWidth: 720)
                            .groupRow(vertical: 0).padding(.bottom, 10)
                            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { playerHeight = $0 }
                    } else if let job = app.recordings.job(meeting: meetingId) {
                        SoundOnItsWay(job: job).groupRow(vertical: 0).padding(.bottom, 10)
                            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { playerHeight = $0 }
                    }
                }
            }
        } else if let error {
            ErrorMessageView(error, retry: { Task { await load() } }).padding(24).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        } else {
            SkeletonRows(count: 4, avatar: false).padding(24).frame(maxWidth: 760).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        }
    }

    /// What floats over the end of both columns: the player, or the recording on its way.
    private var bottom: CGFloat { meeting?.audio != nil || app.recordings.job(meeting: meetingId) != nil ? playerHeight : 0 }

    private func notes(_ m: Meeting) -> some View { MeetingNotesView(meeting: m, bottom: bottom, problem: error, retry: { Task { await load() } }) { show($0) } }

    private func transcript(_ m: Meeting, _ lines: MeetingLines) -> some View {
        MeetingTranscriptView(meeting: m, lines: lines, target: $target, bottom: bottom)
    }

    private func show(_ ms: Int) {
        part = .transcript
        target = MeetingTarget(meetingId: meetingId, atMs: ms)
    }

    private func load() async {
        store.meetings.restoreText(meetingId)
        do {
            try await store.meetings.open(meetingId)
            error = nil
        } catch {
            let e = AcornError.from(error)
            if e.status == 404 { gone = true } else if e.code != "cancelled" { self.error = e }
        }
    }

    // MARK: Menu

    private var menu: some View {
        Menu {
            if let meeting {
                if meeting.state == .done || meeting.state == .failed {
                    Section("Copy") {
                        if let text = store.meetings.markdown(of: meetingId), !text.isEmpty { Button("Notes", systemImage: "doc.text") { copy(text, String(localized: "Copied the notes")) } }
                        Button("Transcript", systemImage: "text.quote") { copyTranscript(meeting) }.disabled(meeting.transcript.segments == 0)
                    }
                    Menu(PlatformTouch.isTouch ? "Share As" : "Export As", systemImage: "square.and.arrow.up") {
                        ForEach(MeetingExport.allCases) { f in Button(f.title) { export(meeting, f) } }
                        if meeting.audio != nil { Button("Sound") { exportSound(meeting) } }
                    }
                    Divider()
                    Button("Write the Notes Again…", systemImage: "arrow.triangle.2.circlepath") { rewrites = true }.disabled(meeting.transcript.segments == 0)
                    if meeting.audio != nil {
                        Button("Transcribe Again", systemImage: "waveform.badge.magnifyingglass") { store.attempt { try await $0.meetings.transcribe(meetingId) } }
                            .disabled(meeting.transcript.state == .working)
                    }
                }
                if store.bots.count > 1 {
                    Menu("Belongs to", systemImage: "person.crop.circle") {
                        Picker("Bot", selection: Binding(get: { meeting.botId }, set: { id in store.attempt { try await $0.meetings.setBot(meetingId, botId: id) } })) {
                            ForEach(store.bots) { Text($0.name).tag($0.id) }
                        }
                        .pickerStyle(.inline).labelsHidden()
                    }
                }
                if let url = meeting.url, !url.isEmpty { Button("Copy the Call's Link", systemImage: "link") { copy(url, String(localized: "Copied the link")) } }
                Divider()
                Button("Delete", systemImage: "trash", role: .destructive) { delete(meeting) }
            }
        } label: {
            if exporting { ProgressView().controlSize(.small) } else { Image(systemName: "ellipsis") }
        }
        #if os(macOS)
        .menuStyle(.button).buttonStyle(.acornIcon(size: 26))
        #endif
        .menuIndicator(.hidden).fixedSize()
        .disabled(meeting == nil || gone || exporting)
        .help("Copy, export, delete").accessibilityLabel("Meeting actions").accessibilityIdentifier("meeting.menu")
        .sheet(isPresented: $rewrites) { if let meeting { RewriteSheet(meeting: meeting).environment(store).environment(app) } }
    }

    private func copy(_ text: String, _ note: String) {
        Clipboard.copy(text)
        app.root.notice = AppModel.Notice(text: note, symbol: "doc.on.doc.fill")
    }

    private func copyTranscript(_ m: Meeting) {
        let lines = store.meetings.transcript(meetingId)
        store.attempt { _ in
            if !lines.hasLoaded { await lines.load() }
            if let e = lines.error, !lines.hasLoaded { throw e }
            copy(Self.text(lines.segments, m), String(localized: "Copied the transcript"))
        }
    }

    /// "[1:04] Ada: Good morning", one line each.
    static func text(_ lines: [MeetingSegment], _ m: Meeting) -> String {
        lines.map { "[\(MeetingTime.clock(ms: $0.startMs))] \(m.speaker($0.speakerId)?.shownName ?? String(localized: "Speaker")): \($0.text)" }.joined(separator: "\n")
    }

    private var fileName: String {
        let clean = (meeting?.shownTitle ?? String(localized: "Meeting")).components(separatedBy: CharacterSet(charactersIn: "/:\\")).joined(separator: "-")
        return String(clean.prefix(80))
    }

    private func export(_ m: Meeting, _ format: MeetingExport) {
        exporting = true
        Task {
            do {
                let file = try await FileExport.temporaryFile(store.api.exportMeeting(m.id, format), name: "\(fileName).\(format.rawValue)")
                exporting = false // the panel may stay open for long
                try await FileExport.saveOrShare(file)
            } catch {
                exporting = false
                store.report(error)
            }
        }
    }

    private func exportSound(_ m: Meeting) {
        exporting = true
        Task {
            do {
                let file = try await store.api.downloadMeetingAudio(m.id, name: fileName, contentType: m.audio?.contentType)
                exporting = false
                try await FileExport.saveOrShare(file)
            } catch {
                exporting = false
                store.report(error)
            }
        }
    }

    private func delete(_ m: Meeting) {
        Task {
            do {
                try await app.root.delete(.meeting(m))
                if app.meetingPlayer.isOpen(m.id) { app.meetingPlayer.stop() }
                goBack()
            } catch { store.report(error) }
        }
    }
}

// MARK: - While it goes on

/// The call itself: how far the bot is, the time, the words as they come.
private struct LivePage: View {
    var meeting: Meeting
    var lines: MeetingLines
    @Binding var target: MeetingTarget?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var speaker: SpeakerRef?
    @State private var narrow = false

    @Environment(\.dynamicTypeSize) private var typeSize

    private struct SpeakerRef: Identifiable { var id: String }

    var body: some View {
        Group {
            if typeSize.isAccessibilitySize {
                // The head alone can be higher than the screen.
                ScrollView {
                    VStack(spacing: 0) { head }
                    MeetingTranscriptView(meeting: meeting, lines: lines, target: $target).containerRelativeFrame(.vertical) { h, _ in h * 0.8 }
                }
            } else {
                VStack(spacing: 0) {
                    head
                    MeetingTranscriptView(meeting: meeting, lines: lines, target: $target)
                }
            }
        }
        // Words that wrap make the page tall when it is asked for its least
        // size, and the window's content then grew over the window.
        .frame(minHeight: 0, maxHeight: .infinity, alignment: .top)
        .sheet(item: $speaker) { SpeakerSheet(meetingId: meeting.id, speakerId: $0.id).environment(store).environment(app) }
    }

    @ViewBuilder private var head: some View {
            VStack(alignment: .leading, spacing: 14) {
                MeetingHead(meeting: meeting) { speaker = SpeakerRef(id: $0) }
                let layout = narrow ? AnyLayout(VStackLayout(alignment: .leading, spacing: 12)) : AnyLayout(HStackLayout(spacing: 12))
                layout {
                    state.frame(maxWidth: .infinity, alignment: .leading)
                    LiveControls(meeting: meeting)
                }
                if meeting.state == .waiting {
                    Text("Someone in the call must let \(store.bot(meeting.botId)?.name ?? String(localized: "the bot")) in. It waits up to \(store.meetings.setup?.settings.waitMinutes ?? 10) minutes.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                        .transition(.reveal)
                }
            }
            .padding(.horizontal, PageMetrics.horizontal).padding(.top, PlatformTouch.isTouch ? 8 : 18).padding(.bottom, 14)
            .frame(maxWidth: 760, alignment: .leading).frame(maxWidth: .infinity)
            .onGeometryChange(for: Bool.self) { $0.size.width < 520 } action: { narrow = $0 }
            .animation(Motion.standard, value: meeting.state)
            RowDivider(inset: 0)
    }

    @ViewBuilder private var state: some View {
        if meeting.state.isLive {
            HStack(spacing: 8) {
                LiveDot(state: meeting.state)
                Text(meeting.state == .live ? String(localized: "Live") : meeting.stateWords).font(.acornHeadline).foregroundStyle(meeting.state.tint)
                MeetingClock(meeting: meeting).font(.acornHeadline).foregroundStyle(AcornColor.ink)
            }
            .accessibilityElement(children: .combine)
        } else if meeting.state == .scheduled {
            Label(UpcomingTime.words(meeting.date), systemImage: "calendar").font(.acornHeadline).foregroundStyle(AcornColor.ink)
        } else {
            StepLine(steps: [String(localized: "Joining"), narrow ? String(localized: "Waiting") : String(localized: "Waiting to be let in"), String(localized: "Live")], current: meeting.state == .joining ? 0 : 1, tint: meeting.state.tint, rests: meeting.state == .waiting)
        }
    }
}

/// In the player's place while the sound is still on this device.
private struct SoundOnItsWay: View {
    var job: RecordingJob
    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "arrow.up").font(.system(size: 12, weight: .semibold)).foregroundStyle(AcornColor.accent).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 4) {
                Text(JobWords.sending(job)).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                if case .sending(let p) = job.phase { ProgressLine(value: p) }
            }
        }
        .padding(.horizontal, 16).padding(.vertical, 11)
        .frame(maxWidth: 360)
        .acornFloating(radius: Radius.xl)
    }
}

/// A link or a card leads to a meeting that was deleted: say so, and show the way back.
struct DeletedMeetingView: View {
    var meetingId: String
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    /// The server keeps deleted things for 30 days; nil until its list is read.
    private var kept: Bool? { store.deletedThings.map { $0.contains { $0.kind == .meeting && $0.id == meetingId } } }

    var body: some View {
        EmptyStateView(symbol: "trash", title: String(localized: "This meeting was deleted"),
                       message: kept == false ? String(localized: "It is not in Deleted any more, so it cannot come back.") : String(localized: "It stays in Deleted for 30 days. You can bring it back from there.")) {
            if kept != false {
                HStack(spacing: 8) {
                    Button("Restore") { store.attempt { _ = try await $0.restore(.meeting, id: meetingId) } }.buttonStyle(.acornPrimary(small: true))
                    Button("Open Deleted") { app.openSettings(SettingsTarget(.deleted)) }.buttonStyle(.acornSecondary(small: true))
                }
            }
        }
        .animation(Motion.fade, value: kept)
        .accessibilityIdentifier("meeting.deleted")
        .task { try? await store.loadDeleted() }
    }
}
