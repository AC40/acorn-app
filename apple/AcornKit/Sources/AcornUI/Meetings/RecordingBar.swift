import AcornKit
import SwiftUI

// What this device records, and what is on its way to the server: a thin bar
// that stays in every screen, and the rows on the Meetings page.

/// The bar over the page. It shows one thing: the recording, else what needs
/// the user, else what is being sent, else the sound that plays.
struct MeetingStrips: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        let mode = Mode(app)
        ZStack {
            if let mode {
                VStack(spacing: 0) {
                    MeetingStrip(mode: mode).id(mode.kind).transition(.swap)
                    Rectangle().fill(AcornColor.hairline).frame(height: 1)
                }
                .background(AcornColor.canvas)
                .transition(.reveal)
            }
        }
        .animation(Motion.gentle(Motion.standard), value: mode?.kind)
    }

    enum Mode {
        case recording(RecordingJob)
        case call(DetectedCall)
        case unfinished(RecordingJob)
        case failed(RecordingJob, AcornError)
        case problem(AcornError)
        case sending(RecordingJob)
        case sent(String)
        case playing

        var kind: String {
            switch self {
            case .recording: "recording"
            case .call: "call"
            case .unfinished(let j): "unfinished" + j.id
            case .failed(let j, _): "failed" + j.id
            case .problem: "problem"
            case .sending: "sending"
            case .sent: "sent"
            case .playing: "playing"
            }
        }

        @MainActor init?(_ app: AppModel) {
            let desk = app.recordings, onPage = app.selection == .meetings
            if let job = desk.current { self = .recording(job); return }
            if let call = desk.recorder?.call, app.windowChat == nil { self = .call(call); return }
            if let e = desk.problem, app.meetingSheet != .record { self = .problem(e); return }
            // The Meetings page has rows for these.
            if !onPage {
                if let j = desk.visible.first(where: { $0.phase == .unfinished }) { self = .unfinished(j); return }
                for j in desk.visible { if case .failed(let e) = j.phase { self = .failed(j, e); return } }
                if let j = desk.visible.first { self = .sending(j); return }
            }
            if let id = desk.lastSent { self = .sent(id); return }
            let p = app.meetingPlayer
            if let id = p.meetingId, p.pageOnScreen != id, p.isPlaying || p.time > 0 { self = .playing; return }
            return nil
        }
    }
}

private struct MeetingStrip: View {
    var mode: MeetingStrips.Mode
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var starting = false

    var body: some View {
        HStack(spacing: 10) {
            switch mode {
            case .recording(let job): RecordingLine(job: job)
            case .call(let call):
                sign("phone.fill", AcornColor.moss)
                words("Call in \(call.app)", "Take notes of it on this Mac?")
                Button("Not Now") { app.recordings.recorder?.dismissCall() }.buttonStyle(.acornSecondary(small: true))
                Button("Take Notes") { take(call) }.buttonStyle(.acornPrimary(small: true)).disabled(starting)
                    .accessibilityIdentifier("recording.take")
            case .unfinished(let job):
                sign("exclamationmark.triangle.fill", AcornColor.amber)
                words("Unfinished recording", JobWords.unfinished(job))
                JobButtons(job: job)
            case .failed(let job, let e):
                sign("exclamationmark.triangle.fill", AcornColor.rust)
                words("The recording was not sent", e.message)
                JobButtons(job: job)
            case .problem(let e):
                sign("exclamationmark.triangle.fill", AcornColor.rust)
                words(e.message, e.hint ?? "")
                close("Close") { app.recordings.problem = nil }
            case .sending(let job):
                SpinnerRing(color: AcornColor.accent, size: 13)
                words(JobWords.sending(job), job.shownTitle)
            case .sent(let id):
                let sent = SentWords(store.meetings.meeting(id), setup: store.meetings.setup)
                sign(sent.isGood ? "checkmark.circle.fill" : "exclamationmark.triangle.fill", sent.isGood ? AcornColor.moss : AcornColor.amber)
                words("Recording sent", sent.text)
                if sent.needsKey {
                    Button("Add Key…") { app.recordings.clearLastSent(); app.openMeetingSettings("Transcript and notes") }.buttonStyle(.acornSecondary(small: true))
                }
                Button("Open") { app.recordings.clearLastSent(); app.open(meeting: id) }.buttonStyle(.acornSecondary(small: true))
                close("Close") { app.recordings.clearLastSent() }
                    .task(id: sent) {
                        try? await Task.sleep(for: .seconds(sent.isGood ? 8 : 20))
                        if !Task.isCancelled { app.recordings.clearLastSent() }
                    }
            case .playing: playing
            }
        }
        .font(.acornCallout)
        .dynamicTypeSize(...DynamicTypeSize.accessibility1)
        .padding(.horizontal, 14).padding(.vertical, 7)
        .frame(minHeight: 40)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("recording.bar")
    }

    @ViewBuilder private var playing: some View {
        let p = app.meetingPlayer
        Button { if p.isPlaying { p.pause() } else { p.resume() } } label: { Image(systemName: p.isPlaying ? "pause.fill" : "play.fill").contentTransition(.symbolEffect(.replace)) }
            .buttonStyle(.acornIcon()).accessibilityLabel(p.isPlaying ? "Pause" : "Play")
        Button { if let id = p.meetingId { app.open(meeting: id) } } label: {
            HStack(spacing: 6) {
                Text(p.title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                Text(MeetingTime.clock(p.time)).monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
                Spacer(minLength: 0)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow(inset: -5)).accessibilityHint("Opens the meeting")
        close("Stop playing") { p.stop() }
    }

    private func sign(_ symbol: String, _ tint: Color) -> some View {
        Image(systemName: symbol).font(.system(size: 12, weight: .semibold)).foregroundStyle(tint).accessibilityHidden(true)
    }

    private func words(_ title: String, _ detail: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
            if !detail.isEmpty { Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }

    private func close(_ title: String, _ run: @escaping () -> Void) -> some View {
        Button(action: run) { Image(systemName: "xmark").font(.system(size: 10, weight: .bold)) }.buttonStyle(.acornIcon(size: 24)).accessibilityLabel(title)
    }

    private func take(_ call: DetectedCall) {
        starting = true
        Task {
            _ = await app.startRecording(.mac, title: call.app + " call", app: call)
            starting = false
        }
    }
}

/// What happens with a recording that reached the server.
struct SentWords: Hashable {
    var text = "The server writes it down now."
    var isGood = true
    var needsKey = false

    init(_ m: Meeting?, setup: MeetingSetup?) {
        // Without a key the words that this device heard are the transcript.
        if let p = m?.transcript.problem, m?.transcript.state == .failed {
            isGood = false
            needsKey = p.code == "voice_needs_key"
            text = needsKey ? "Its sound is saved. To write it down, Acorn needs an ElevenLabs key." : "Its sound is saved. " + p.message
        } else if m?.transcript.state == .final {
            text = "It is written down."
        } else if setup?.transcriber.state == .needsKey {
            text = m?.transcript.segments ?? 0 > 0 ? "Its words are saved, as this device heard them." : "Its sound is saved."
        }
    }
}

/// The recording itself: state, time, how loud it is, and the buttons.
private struct RecordingLine: View {
    var job: RecordingJob
    @Environment(AppModel.self) private var app

    var body: some View {
        let desk = app.recordings
        let state = desk.recorder?.state ?? .idle
        Button { if let id = job.meetingId { app.open(meeting: id) } } label: {
            HStack(spacing: 10) {
                switch state {
                case .paused: Image(systemName: "pause.fill").font(.system(size: 11)).foregroundStyle(AcornColor.amber)
                case .finishing, .askingPermission: SpinnerRing(color: AcornColor.accent, size: 13)
                default: PulsingDot(color: AcornColor.rust)
                }
                VStack(alignment: .leading, spacing: 0) {
                    HStack(spacing: 6) {
                        Text(title(state)).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                        if state == .recording || state == .paused {
                            TimelineView(.periodic(from: .now, by: 1)) { _ in
                                Text(MeetingTime.clock(desk.recorder?.elapsed ?? 0)).monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
                            }
                        }
                    }
                    if let line = desk.recorder?.warning {
                        Text(line).font(.acornCaption).foregroundStyle(AcornColor.amber).lineLimit(4).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                    } else if !job.title.isEmpty {
                        Text(job.title).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                    }
                }
                Spacer(minLength: 4)
                if state == .recording, let recorder = desk.recorder {
                    LevelMeter(shows: job.source == .mac ? 2 : 1) { [weak recorder] in recorder?.levels ?? RecordingLevels() }
                        .frame(width: job.source == .mac ? 58 : 26, height: 18)
                        .accessibilityHidden(true)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow(inset: -5))
        .accessibilityElement(children: .combine)
        .accessibilityHint(job.meetingId == nil ? "" : "Opens the meeting")
        RecordingControls(desk: desk)
    }

    private func title(_ s: RecordingState) -> String {
        switch s {
        case .askingPermission: "Waiting for your OK"
        case .paused: "Paused"
        case .finishing: "Saving the recording"
        default: "Recording"
        }
    }
}

/// Pause and stop, in the bar and on the meeting's page.
struct RecordingControls: View {
    var desk: RecordingDesk

    var body: some View {
        let state = desk.recorder?.state ?? .idle
        HStack(spacing: 8) {
            Button { if state == .paused { desk.resume() } else { desk.pause() } } label: {
                Image(systemName: state == .paused ? "record.circle" : "pause.fill").contentTransition(.symbolEffect(.replace))
            }
            .buttonStyle(.acornIcon(size: 30))
            .help(state == .paused ? "Go on recording" : "Pause").accessibilityLabel(state == .paused ? "Go on recording" : "Pause the recording")
            .accessibilityIdentifier("recording.pause")
            Button("Stop") { Haptics.tap(); desk.stop() }
                .buttonStyle(.acornPrimary(small: true, danger: true))
                .accessibilityLabel("Stop the recording")
                .accessibilityIdentifier("recording.stop")
        }
        .disabled(state != .recording && state != .paused)
        .fixedSize()
    }
}

// MARK: - Recordings on their way

enum JobWords {
    static func unfinished(_ j: RecordingJob) -> String {
        let when = "\(j.startedAt.dayName) \(j.startedAt.formatted(date: .omitted, time: .shortened))"
        return "Acorn closed while it recorded. " + when + (j.durationMs > 0 ? ", " + MeetingTime.length(ms: j.durationMs) : "")
    }

    static func sending(_ j: RecordingJob) -> String {
        switch j.phase {
        case .sending(let p) where p > 0: "Sending \(Int(p * 100))%"
        case .sending: "Sending"
        default: "Waiting for the server"
        }
    }
}

extension RecordingJob {
    var shownTitle: String { title.isEmpty ? (source == .room ? "Talk" : source == .file ? "Audio file" : app.map { $0 + " call" } ?? "Call") : title }
}

/// Save, send again, or throw away.
struct JobButtons: View {
    var job: RecordingJob
    @Environment(AppModel.self) private var app
    @State private var asks = false

    var body: some View {
        HStack(spacing: 8) {
            Button { asks = true } label: { Image(systemName: "trash") }
                .buttonStyle(.acornIcon()).help("Discard").accessibilityLabel("Discard the recording")
            if job.phase == .unfinished {
                Button("Save") { app.recordings.finish(job) }.buttonStyle(.acornPrimary(small: true)).disabled(app.recordings.recorder == nil)
            } else {
                Button("Try Again") { app.recordings.retry(job) }.buttonStyle(.acornSecondary(small: true))
            }
        }
        .fixedSize()
        .confirmationDialog("Discard this recording?", isPresented: $asks, titleVisibility: .visible) {
            Button("Discard", role: .destructive) { app.recordings.discard(job) }
        } message: { Text("Its sound is only on this device. It can't come back.") }
    }
}

/// The recordings of this device that the server does not have yet.
struct JobRows: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        let jobs = app.recordings.visible
        if !jobs.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text("On this device").acornSectionLabel().padding(.horizontal, 4).accessibilityAddTraits(.isHeader)
                VStack(spacing: 0) {
                    ForEach(Array(jobs.enumerated()), id: \.element.id) { i, j in
                        if i > 0 { RowDivider(inset: 54) }
                        JobRow(job: j)
                    }
                }
                .acornSurface()
            }
        }
    }
}

private struct JobRow: View {
    var job: RecordingJob

    var body: some View {
        HStack(alignment: .center, spacing: 12) {
            SymbolTile(symbol, tint: tint, size: 30)
            VStack(alignment: .leading, spacing: 3) {
                Text(job.phase == .unfinished ? "Unfinished recording found" : job.shownTitle).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                Text(words).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                if case .sending(let p) = job.phase {
                    ProgressLine(value: p).padding(.top, 2)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            switch job.phase {
            case .unfinished, .failed: JobButtons(job: job)
            default: EmptyView()
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .animation(Motion.gentle(Motion.standard), value: job.phase)
    }

    private var words: String {
        switch job.phase {
        case .unfinished: JobWords.unfinished(job)
        case .failed(let e): [e.message, e.hint ?? ""].filter { !$0.isEmpty }.joined(separator: " ")
        default: [JobWords.sending(job), job.durationMs > 0 ? MeetingTime.length(ms: job.durationMs) : ""].filter { !$0.isEmpty }.joined(separator: " · ")
        }
    }

    private var symbol: String {
        switch job.phase {
        case .unfinished, .failed: "exclamationmark.triangle.fill"
        default: "arrow.up"
        }
    }
    private var tint: Color {
        switch job.phase {
        case .unfinished: AcornColor.amber
        case .failed: AcornColor.rust
        default: AcornColor.accent
        }
    }
}

/// How far something is, as a thin line.
struct ProgressLine: View {
    var value: Double
    var body: some View {
        GeometryReader { g in
            Capsule().fill(AcornColor.hairlineStrong)
                .overlay(alignment: .leading) { Capsule().fill(AcornColor.accent).frame(width: max(4, g.size.width * min(1, max(0, value)))) }
        }
        .frame(height: 4)
        .animation(Motion.gentle(Motion.standard), value: value)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Progress").accessibilityValue("\(Int(value * 100)) percent")
    }
}

// MARK: - iPhone: over all tabs

extension View {
    /// The bar at the top of the window, above every tab and page.
    @ViewBuilder func recordingStrip() -> some View {
        #if os(iOS)
        VStack(spacing: 0) {
            MeetingStrips()
            self
        }
        .background(AcornColor.canvas.ignoresSafeArea())
        #else
        self
        #endif
    }
}

// MARK: - Menu bar of the Mac

#if os(macOS)
/// A call or a recording in the menu bar window.
struct MeetingMenuBarRows: View {
    var openMain: () -> Void
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        let desk = app.recordings, now = store.meetings.now.filter { $0.id != desk.current?.meetingId }
        if let job = desk.current {
            Text("Recording").acornSectionLabel()
            HStack(spacing: 10) { RecordingLine(job: job) }.font(.acornCallout).padding(10).acornSurface()
        } else if let call = desk.recorder?.call {
            Text("Call in \(call.app)").acornSectionLabel()
            HStack(spacing: 8) {
                Text("Take notes of it?").font(.acornCallout).foregroundStyle(AcornColor.ink)
                Spacer()
                Button("Not Now") { desk.recorder?.dismissCall() }.buttonStyle(.acornSecondary(small: true))
                Button("Take Notes") { Task { _ = await app.startRecording(.mac, title: call.app + " call", app: call) } }.buttonStyle(.acornPrimary(small: true))
            }
            .padding(10).acornSurface()
        }
        if !now.isEmpty {
            Text("In a call").acornSectionLabel()
            ForEach(now.prefix(3)) { m in
                Button { openMain(); app.open(meeting: m.id) } label: {
                    HStack(spacing: 8) {
                        MeetingIcon(meeting: m, size: 24)
                        Text(m.shownTitle).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                        Spacer(minLength: 4)
                        if m.state.isLive { MeetingClock(meeting: m) } else { Text(m.stateWords).lineLimit(1) }
                    }
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .padding(8).acornSurface()
                }
                .buttonStyle(.acornTile(Radius.l))
            }
        }
    }
}
#endif
