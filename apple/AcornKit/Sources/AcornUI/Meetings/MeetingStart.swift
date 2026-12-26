import AcornKit
import AVFoundation
import SwiftUI
import UniformTypeIdentifiers

// What starts a meeting: a link for a bot, a recording, a file.

/// "Send a bot to a call": the field for the link, and what is missing before it works.
struct SendBotBox: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var link = ""
    @State private var botId: String?
    @State private var sending = false
    @State private var error: AcornError?
    @FocusState private var focused: Bool

    var body: some View {
        let joiner = store.meetings.setup?.joiner
        VStack(alignment: .leading, spacing: 10) {
            if let joiner, joiner.state == .notSetUp {
                HintRow(symbol: "phone.arrow.up.right", title: String(localized: "Send a bot to a call"), message: String(localized: "It joins Google Meet, Teams, Zoom and Webex and takes notes. Your server needs one more part for it."), action: String(localized: "Set Up…")) {
                    app.openMeetingSettings(String(localized: "Joining calls"))
                }
            } else {
                field
                if let joiner, joiner.state != .ready { JoinerNote(joiner: joiner) }
                if let error { ErrorMessageView(error).transition(.reveal) }
            }
        }
        .animation(Motion.standard, value: error)
        .animation(Motion.standard, value: joiner?.state)
    }

    private var field: some View {
        let platform = MeetingLink.platform(of: link)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                Image(systemName: "phone.arrow.up.right.fill").font(.system(size: 13, weight: .semibold)).foregroundStyle(AcornColor.plum).accessibilityHidden(true)
                TextField(PlatformTouch.isTouch ? "Link of a call" : "Paste the link of a call to send a bot", text: $link)
                    .textFieldStyle(.plain).font(.acornBody).focused($focused)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never).keyboardType(.URL).submitLabel(.send)
                    #endif
                    .onSubmit(send)
                    .onChange(of: link) { error = nil }
                    // Back from another page, the keyboard does not come up by itself.
                    .onDisappear { focused = false }
                    .accessibilityIdentifier("meetings.link")
                if link.isEmpty {
                    PasteLink { link = $0 }
                } else {
                    Button { link = ""; error = nil } label: { Image(systemName: "xmark.circle.fill").font(.system(size: 13)).foregroundStyle(AcornColor.inkTertiary) }
                        .buttonStyle(.plain).accessibilityLabel("Clear the link")
                }
            }
            if !link.isEmpty {
                HStack(spacing: 10) {
                    MeetingBotMenu(title: String(localized: "Bot to send"), botId: $botId)
                    if platform != .none { Text(platform.title).font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).lineLimit(1) }
                    Spacer(minLength: 4)
                    Button { app.meetingSheet = .sendBot(link); link = "" } label: { Image(systemName: "clock") }
                        .buttonStyle(.acornIcon()).help("Send it later").accessibilityLabel("Send it later")
                    Button(action: send) {
                        HStack(spacing: 6) {
                            if sending { ProgressView().controlSize(.mini) }
                            Text("Send Bot")
                        }
                    }
                    .buttonStyle(.acornPrimary(small: true))
                    .disabled(sending || MeetingLink.url(in: link) == nil)
                    .accessibilityIdentifier("meetings.send")
                }
                .transition(.reveal)
                if let hint {
                    Text(hint).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true).transition(.reveal)
                }
            }
        }
        .groupRow(vertical: 11)
        .acornField(isFocused: focused, radius: Radius.l)
        .contentShape(Rectangle())
        .onTapGesture { focused = true }
        .animation(Motion.expand, value: link.isEmpty)
        .animation(Motion.expand, value: hint)
    }

    private var hint: String? {
        // What the server said about this link says more.
        guard error == nil else { return nil }
        if link.count > 3, MeetingLink.url(in: link) == nil { return String(localized: "This is no link to a call. Paste the whole link from the invitation.") }
        return MeetingLink.isOther(link) ? String(localized: "This does not look like a call. A bot can join Google Meet, Teams, Zoom and Webex.") : nil
    }

    private func send() {
        guard !sending, let url = MeetingLink.url(in: link) else { return }
        sending = true
        error = nil
        Task {
            do {
                try await store.meetings.join(MeetingJoinRequest(url: url.absoluteString, botId: botId))
                Haptics.success()
                link = ""
                focused = false
            } catch { self.error = AcornError.from(error); Haptics.error() }
            sending = false
        }
    }
}

/// Pastes a link with one click; asks nothing before that.
private struct PasteLink: View {
    var got: (String) -> Void
    var body: some View {
        #if os(iOS)
        PasteButton(payloadType: String.self) { all in if let s = all.first { Task { @MainActor in got(s.trimmingCharacters(in: .whitespacesAndNewlines)) } } }
            .labelStyle(.titleOnly).buttonBorderShape(.capsule).controlSize(.small).tint(AcornColor.accent)
        #else
        Button("Paste") {
            if let s = NSPasteboard.general.string(forType: .string) { got(s.trimmingCharacters(in: .whitespacesAndNewlines)) }
        }
        .buttonStyle(.acornSecondary(small: true))
        #endif
    }
}

/// Why no bot can join right now, in one line.
struct JoinerNote: View {
    var joiner: MeetingJoiner
    @Environment(AppModel.self) private var app

    var body: some View {
        // A long message has the whole width, and the button below it.
        let layout = joiner.message.count > 90 ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4)) : AnyLayout(HStackLayout(spacing: 8))
        layout {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                if joiner.state == .installing {
                    SpinnerRing(color: AcornColor.accent, size: 12)
                    Text([String(localized: "Setting up"), joiner.step].compactMap { $0 }.joined(separator: ": "))
                } else {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(AcornColor.amber).accessibilityHidden(true)
                    Text(joiner.message.isEmpty ? String(localized: "Bots can't join calls right now.") : joiner.message).lineLimit(4).fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 4)
            }
            Button("Details") { app.openMeetingSettings(String(localized: "Joining calls")) }.buttonStyle(.acornLink(.acornCallout))
        }
        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
        .padding(.horizontal, 4)
    }
}

/// The same with a time and a name, for a call that is not now.
struct SendBotSheet: View {
    @State var link: String
    @State private var botId: String?
    @State private var title = ""
    @State private var later = false
    @State private var at = Date().addingTimeInterval(3600)
    @State private var sending = false
    @State private var error: AcornError?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool

    var body: some View {
        let joiner = store.meetings.setup?.joiner
        SheetScaffold(String(localized: "Send a Bot to a Call"), size: CGSize(width: 480, height: 420),
                      confirm: SheetConfirm(later ? String(localized: "Plan") : String(localized: "Send Bot"), disabled: sending || MeetingLink.url(in: link) == nil || joiner?.state == .notSetUp, action: send)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let joiner, joiner.state == .notSetUp {
                        HintRow(symbol: "phone.arrow.up.right", title: String(localized: "One part is missing"), message: String(localized: "Your server needs one more part before a bot can join calls."), action: String(localized: "Set Up…")) {
                            dismiss()
                            app.openMeetingSettings(String(localized: "Joining calls"))
                        }
                    } else if let joiner, joiner.state != .ready { JoinerNote(joiner: joiner) }
                    SettingsGroup(footer: later ? String(localized: "The bot comes at this time and waits to be let in.") : String(localized: "The bot asks to come in at once. Someone in the call lets it in.")) {
                        LabeledField(String(localized: "Link")) {
                            TextField("https://meet.google.com/…", text: $link).textFieldStyle(.plain).font(.acornBody).focused($focused).autocorrectionDisabled()
                                #if os(iOS)
                                .textInputAutocapitalization(.never).keyboardType(.URL)
                                #endif
                        }
                        RowDivider()
                        LabeledField(String(localized: "Name")) { TextField("From the call", text: $title).textFieldStyle(.plain).font(.acornBody) }
                        RowDivider()
                        LabeledField(String(localized: "Bot")) { MeetingBotMenu(title: String(localized: "Bot to send"), botId: $botId) }
                        RowDivider()
                        LabeledField(String(localized: "When")) {
                            VStack(alignment: .leading, spacing: 10) {
                                SegmentedChoice(String(localized: "When"), selection: $later, options: [false, true]) { $0 ? String(localized: "Later") : String(localized: "Now") }.fixedSize().frame(maxWidth: .infinity, alignment: .leading)
                                if later { DatePicker("Time", selection: $at, in: Date()...).labelsHidden().transition(.reveal) }
                            }
                        }
                    }
                    if let error { ErrorMessageView(error) }
                }
                .padding(20)
                .animation(Motion.expand, value: later)
            }
        }
        .onAppear { focused = link.isEmpty }
    }

    private func send() {
        guard let url = MeetingLink.url(in: link) else { return }
        sending = true
        error = nil
        Task {
            do {
                let m = try await store.meetings.join(MeetingJoinRequest(url: url.absoluteString, botId: botId,
                                                                         title: title.trimmingCharacters(in: .whitespaces).isEmpty ? nil : title, joinAt: later ? at : nil))
                Haptics.success()
                dismiss()
                if later { app.root.notice = AppModel.Notice(text: String(localized: "Planned for \(UpcomingTime.words(at))"), symbol: "calendar") } else { app.open(meeting: m.id) }
            } catch { self.error = AcornError.from(error); Haptics.error() }
            sending = false
        }
    }
}

// MARK: - Recording

/// What to record, and what the system must allow first.
struct RecordSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    @State private var source: RecordingSource?
    @State private var title = ""
    @State private var botId: String?
    @State private var starting = false
    /// Goes up when the user comes back from the system's settings.
    @State private var looked = 0

    private var desk: RecordingDesk { app.recordings }
    private var chosen: RecordingSource { source ?? (desk.canRecord(.mac) ? .mac : .room) }

    var body: some View {
        SheetScaffold(desk.canRecord(.mac) ? String(localized: "Record a Call or Talk") : String(localized: "Record a Talk"), size: CGSize(width: 480, height: 460),
                      confirm: SheetConfirm(String(localized: "Record"), disabled: starting || desk.recorder == nil || denied, action: start)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if desk.canRecord(.mac), desk.canRecord(.room) {
                        VStack(spacing: 8) {
                            option(.mac, String(localized: "Record this call"), String(localized: "The sound of the call and your voice. Works with every app, and nobody joins."), "laptopcomputer")
                            option(.room, String(localized: "Record a talk"), String(localized: "The people in this room, with the microphone."), "mic.fill")
                        }
                    } else if desk.recorder == nil {
                        EmptyStateView(symbol: "mic.slash", title: String(localized: "This device can't record"), message: String(localized: "Send a bot to the call, or add an audio file."))
                    } else {
                        Text("Put the \(AuthKind.device) on the table. You can lock it or use other apps meanwhile.").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                    }
                    if let recorder = desk.recorder {
                        PermissionRows(recorder: recorder, source: chosen, tick: looked)
                        SettingsGroup {
                            LabeledField(String(localized: "Name")) { TextField("From what is said", text: $title).textFieldStyle(.plain).font(.acornBody) }
                            RowDivider()
                            LabeledField(String(localized: "Notes by")) { MeetingBotMenu(title: String(localized: "Bot that writes the notes"), botId: $botId) }
                        }
                    }
                    if let e = desk.problem { ErrorMessageView(e) }
                }
                .padding(20)
            }
        }
        .onChange(of: phase) { _, p in if p == .active { looked += 1 } }
        #if os(macOS)
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in looked += 1 }
        #endif
        .onAppear { desk.problem = nil }
    }

    private var denied: Bool {
        _ = looked
        guard let r = desk.recorder else { return false }
        return r.missing(for: chosen).contains { r.permission($0) == .denied }
    }

    private func option(_ s: RecordingSource, _ title: String, _ words: String, _ symbol: String) -> some View {
        let on = chosen == s
        return Button { withAnimation(Motion.quick) { source = s } } label: {
            HStack(alignment: .top, spacing: 12) {
                SymbolTile(symbol, tint: on ? AcornColor.accent : AcornColor.inkSecondary, size: 30)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    Text(words).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 4)
                Image(systemName: on ? "checkmark.circle.fill" : "circle").font(.system(size: 16)).foregroundStyle(on ? AcornColor.accent : AcornColor.hairlineStrong)
            }
            .padding(12)
            .acornSurface(on ? AcornColor.accentSoft : AcornColor.surface, stroke: on ? AcornColor.accent.opacity(0.5) : AcornColor.hairline)
        }
        .buttonStyle(.acornTile(Radius.l))
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    private func start() {
        starting = true
        Task {
            if await app.startRecording(chosen, title: title.trimmingCharacters(in: .whitespaces), botId: botId) { dismiss() }
            starting = false
            looked += 1
        }
    }
}

/// What macOS or iOS must allow, why, and the way there when it was refused.
struct PermissionRows: View {
    var recorder: any MeetingRecording
    var source: RecordingSource
    /// Changes when the answer may have changed.
    var tick = 0

    var body: some View {
        let missing = recorder.missing(for: source)
        if !missing.isEmpty {
            SettingsGroup(footer: missing.contains { recorder.permission($0) == .denied } ? String(localized: "After you turned it on, come back here.") : nil) {
                ForEach(Array(missing.enumerated()), id: \.element) { i, p in
                    if i > 0 { RowDivider(inset: 52) }
                    row(p, denied: recorder.permission(p) == .denied)
                }
            }
        }
    }

    private func row(_ p: RecordingPermission, denied: Bool) -> some View {
        SettingsRow(icon: p == .microphone ? "mic.fill" : "speaker.wave.2.fill", iconTint: denied ? AcornColor.amber : AcornColor.sky,
                    title: p.title, subtitle: denied ? p.deniedWords : p.askWords) {
            if denied { Button(String(localized: "Open Settings (short)", defaultValue: "Open Settings")) { recorder.openSettings(for: p) }.buttonStyle(.acornSecondary(small: true)) }
        }
    }
}

extension RecordingPermission {
    var title: String { self == .microphone ? String(localized: "Microphone") : String(localized: "System audio recording") }
    var askWords: String {
        self == .microphone ? String(localized: "To hear you. The system asks when you start.") : String(localized: "To hear the others in the call. macOS asks when you start. Acorn does not see your screen.")
    }
    var deniedWords: String {
        self == .microphone ? String(localized: "It is turned off for Acorn, so nothing you say is heard.") : String(localized: "It is turned off for Acorn, so the others are not heard.")
    }
}

// MARK: - Files

/// Audio files the user adds.
enum AudioFile {
    static let types: [UTType] = [.audio, .mpeg4Movie, .quickTimeMovie]

    static func isAudio(_ url: URL) -> Bool {
        guard let t = UTType(filenameExtension: url.pathExtension) else { return false }
        return types.contains { t.conforms(to: $0) }
    }

    static func contentType(_ url: URL) -> String {
        UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
    }

    /// Reads the length and the day of the file, keeps a copy, and sends it.
    @MainActor static func add(_ url: URL, app: AppModel, store: AcornStore) async {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        do {
            let asset = AVURLAsset(url: url)
            let (seconds, tracks) = try await (asset.load(.duration).seconds, asset.loadTracks(withMediaType: .audio))
            guard !tracks.isEmpty, seconds.isFinite, seconds > 0 else { throw AcornError(code: "no_sound", message: String(localized: "“\(url.lastPathComponent)” has no sound in it.")) }
            let made = try? url.resourceValues(forKeys: [.creationDateKey]).creationDate
            try await app.recordings.add(file: url, title: url.deletingPathExtension().lastPathComponent, contentType: contentType(url), durationMs: Int(seconds * 1000),
                                         recordedAt: made)
            Haptics.success()
        } catch let e as AcornError {
            store.report(e)
        } catch {
            store.report(AcornError(code: "audio_file", message: String(localized: "Acorn can't read “\(url.lastPathComponent)”."), hint: String(localized: "It takes the usual audio files, such as m4a, mp3 and wav.")))
        }
    }
}
