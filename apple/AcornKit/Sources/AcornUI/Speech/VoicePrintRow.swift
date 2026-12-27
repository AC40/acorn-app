import AcornSpeech
import SwiftUI

/// "Your voice" (Settings › Voice › Calls): the user teaches the server their
/// voice, so that calls can tell them from other people.
struct VoicePrintRow: View {
    var print: VoicePrint
    var changed: (VoicePrint) -> Void
    @Environment(AcornStore.self) private var store
    @State private var teaching = false
    @State private var confirms = false
    @State private var error: AcornError?

    var body: some View {
        RowDivider()
        SettingsRow(title: String(localized: "Your voice"), subtitle: Self.subtitle(print)) {
            HStack(spacing: Space.s) {
                Tag(String(localized: "Beta"), tint: AcornColor.amber)
                if print.taught {
                    ChoiceMenu(String(localized: "Your voice"), value: String(localized: "Taught")) {
                        Button("Teach Again…") { teaching = true }
                        Button("Forget My Voice…", role: .destructive) { confirms = true }
                    }
                    .confirmationDialog("Forget your voice?", isPresented: $confirms, titleVisibility: .visible) {
                        Button("Forget My Voice", role: .destructive, action: forget)
                    } message: {
                        Text("Deletes your voice print from the server. Calls continue without speaker recognition.")
                    }
                } else {
                    Button("Teach…") { teaching = true }
                        .buttonStyle(.acornSecondary(small: true))
                        .accessibilityLabel("Teach your voice")
                }
            }
            .accessibilityIdentifier("settings.voice.print")
            .holdsChoice()
        }
        .sheet(isPresented: $teaching) { VoicePrintSheet(saved: changed) }
        if let error {
            RowDivider()
            ErrorMessageView(error).groupRow(vertical: Space.s)
        }
    }

    static func subtitle(_ print: VoicePrint) -> String {
        guard print.taught else { return String(localized: "Recognize your voice in calls with multiple speakers.") }
        return (print.at.map { String(localized: "Taught on \($0.formatted(date: .abbreviated, time: .omitted)).") } ?? String(localized: "Taught."))
            + " " + String(localized: "Identifies speakers in notes and blocks voice approvals from others. Not 100% accurate.")
    }

    private func forget() {
        error = nil
        Task {
            do {
                try await store.api.forgetVoice()
                changed(VoicePrint(taught: false))
            } catch { self.error = AcornError.from(error) }
        }
    }
}

/// The user reads a text aloud, and the server learns their voice from it.
struct VoicePrintSheet: View {
    var saved: (VoicePrint) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @State private var recorder: VoiceRecorder
    @State private var step: Step
    @State private var error: AcornError?

    enum Step { case reading, learning, learned }

    init(recorder: VoiceRecorder = VoiceRecorder(), step: Step = .reading, error: AcornError? = nil, saved: @escaping (VoicePrint) -> Void) {
        self.saved = saved
        _recorder = State(initialValue: recorder)
        _step = State(initialValue: step)
        _error = State(initialValue: error)
    }

    static let text = String(localized: "The sun was already low when we walked down to the harbor. A small boat came in, and two men threw the ropes to a boy on the wall. He caught the first one, missed the second one, and laughed. We bought bread, cheese and a bag of cherries, and sat on the steps until it got dark. Later a band played in front of the old theater, and nobody wanted to go home.")

    var body: some View {
        SheetScaffold(String(localized: "Teach Your Voice"), size: CGSize(width: 500, height: 610), cancelTitle: step == .learned ? nil : String(localized: "Cancel"), confirm: confirm) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if step == .learned {
                        learned
                    } else {
                        lesson
                    }
                }
                .padding(20)
            }
            .background(AcornColor.page)
        }
        .animation(Motion.standard, value: step)
        .animation(Motion.standard, value: recorder.phase)
        .onChange(of: recorder.phase) { _, phase in if phase == .done { learn() } }
        // The microphone never stays open behind a locked screen.
        .onChange(of: scenePhase) { _, phase in if phase == .background { recorder.cancel() } }
        .onDisappear { recorder.cancel() }
        .interactiveDismissDisabled(step == .learning)
        .accessibilityIdentifier("voice.print")
    }

    private var confirm: SheetConfirm? {
        if step == .learned { return SheetConfirm(String(localized: "Done")) { dismiss() } }
        if step == .learning { return SheetConfirm(String(localized: "Learning…"), disabled: true) {} }
        switch recorder.phase {
        case .recording: return SheetConfirm(String(localized: "Stop")) { recorder.cancel() }
        case .preparing: return SheetConfirm(String(localized: "Start"), disabled: true) {}
        default: return SheetConfirm(problem == nil ? String(localized: "Start") : String(localized: "Try Again"), action: start)
        }
    }

    private var problem: AcornError? { error ?? recorder.problem.map { AcornError($0) } }

    // MARK: Parts

    @ViewBuilder private var lesson: some View {
        Text("Press Start and read aloud in a quiet room (or speak naturally in any language) for about 20 seconds.")
            .font(.acornBody).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
        Text(Self.text)
            .font(.acornTitle.weight(.regular)).foregroundStyle(AcornColor.ink).lineSpacing(4)
            .fixedSize(horizontal: false, vertical: true)
            .padding(16).frame(maxWidth: .infinity, alignment: .leading).acornGroup()
        if let problem, recorder.phase != .recording, step == .reading {
            ErrorMessageView(problem).transition(.swap)
        } else if step == .learning {
            HStack(spacing: 12) {
                ProgressView().controlSize(.small)
                Text("Learning your voice (first run downloads a 28 MB model).")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .combine)
            .transition(.swap)
        } else if recorder.phase == .recording {
            HStack(spacing: 12) {
                MicrophoneLevel { recorder.level }
                VoicePrintProgress(recorder: recorder)
            }
            .transition(.swap)
        }
        Text("Stores only an encrypted voice print and deletes the recording immediately. Other speakers’ voices are discarded when the call ends.")
            .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
    }

    private var learned: some View {
        VStack(alignment: .leading, spacing: 18) {
            Label("Voice recognition ready.", systemImage: "checkmark.circle.fill").font(.acornTitle).foregroundStyle(AcornColor.moss)
            SettingsGroup {
                SettingsRow(icon: "text.bubble", title: String(localized: "Who said what"), subtitle: String(localized: "Distinguishes you from other speakers in calls."))
                RowDivider()
                SettingsRow(icon: "checkmark.shield", iconTint: AcornColor.moss, title: String(localized: "Voice approvals"),
                            subtitle: String(localized: "Other voices can’t approve requests during a call."))
                RowDivider()
                SettingsRow(icon: "exclamationmark.triangle", iconTint: AcornColor.amber, title: String(localized: "Limitations"),
                            subtitle: String(localized: "Very brief responses from others may still slip through. Falls back to normal behavior when unsure."))
            }
        }
    }

    // MARK: Actions

    private func start() {
        error = nil
        SpeechCenter.shared.quiet()
        Task { await recorder.start() }
    }

    private func learn() {
        guard let sound = recorder.sound, step == .reading else { return }
        step = .learning
        Task {
            do {
                saved(try await store.api.teachVoice(sound))
                Haptics.success()
                step = .learned
            } catch {
                self.error = AcornError.from(error)
                step = .reading
            }
        }
    }
}

/// Fills up while the user speaks; it stands still while they are silent.
private struct VoicePrintProgress: View {
    var recorder: VoiceRecorder

    var body: some View {
        ProgressView(value: min(1, recorder.seconds / VoiceRecorder.enough)).tint(AcornColor.accent)
            .animation(Motion.fade, value: recorder.seconds)
            .accessibilityLabel("Heard so far")
    }
}
