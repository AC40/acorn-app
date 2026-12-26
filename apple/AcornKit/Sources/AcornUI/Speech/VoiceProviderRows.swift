import AcornSpeech
import SwiftUI

/// Who hears and who speaks in voice mode (Settings › Voice › Calls), with
/// what each of them needs.
struct VoiceProviderRows: View {
    var info: VoiceInfo
    var save: (VoiceSettingsPatch) -> Void
    @Environment(AcornStore.self) private var store
    @State private var editing: ProviderKind?

    private var used: Set<String> { [info.settings.hears, info.settings.speaks] }

    var body: some View {
        VStack(spacing: 0) {
            RowDivider()
            SettingsRow(title: String(localized: "Hears with"), subtitle: String(localized: "Writes down what you say.")) {
                choice(String(localized: "Hears with"), info.settings.hears) { save(VoiceSettingsPatch(listenWith: $0)) }
                    .accessibilityIdentifier("settings.voice.hears")
            }
            RowDivider()
            SettingsRow(title: String(localized: "Speaks with"), subtitle: speaksNote) {
                choice(String(localized: "Speaks with"), info.settings.speaks) { save(VoiceSettingsPatch(speakWith: $0)) }
                    .accessibilityIdentifier("settings.voice.speaks")
            }
            if used.contains(VoiceProvider.openAI) {
                RowDivider()
                ProviderRow(name: "OpenAI", kind: .openai, provider: provider(.openai)) { editing = .openai }
            }
            if used.contains(VoiceProvider.ownServer) {
                RowDivider()
                ProviderRow(name: String(localized: "Own server"), kind: .voiceServer, provider: provider(.voiceServer)) { editing = .voiceServer }
            }
        }
        .sheet(item: $editing) { kind in
            ProviderKeySheet(id: Self.id(kind), kind: kind, existing: provider(kind))
        }
    }

    private func choice(_ title: String, _ id: String, set: @escaping (String) -> Void) -> some View {
        PopUpPicker(title, selection: Binding(get: { id }, set: { set($0) })) {
            if !info.providers.contains(where: { $0.id == id }) { Text(id).tag(id) }
            ForEach(info.providers) { p in Text(p.name).tag(p.id) }
        }
    }

    private var speaksNote: String {
        info.providers.first { $0.id == info.settings.speaks }?.exact == false
            ? String(localized: "It may change a few words. So you answer requests of a bot on the screen, not by voice.")
            : String(localized: "Says what your bot answers.")
    }

    private static func id(_ kind: ProviderKind) -> String { kind == .voiceServer ? VoiceProvider.ownServer : kind.rawValue }
    private func provider(_ kind: ProviderKind) -> ProviderInfo? { store.providers.first { $0.id == Self.id(kind) } }
}

/// The models of the user's speech server.
struct VoiceServerModelRows: View {
    var settings: VoiceSettings
    /// Changes when the server has another address.
    var token: String
    var save: (VoiceSettingsPatch) -> Void
    @Environment(AcornStore.self) private var store
    @State private var models = VoiceServerModels()
    @State private var error: AcornError?

    var body: some View {
        VStack(spacing: 0) {
            if settings.hears == VoiceProvider.ownServer {
                VoiceNameRow(title: String(localized: "Hearing model"), choices: models.listening, value: settings.serverListenModel ?? "") { save(VoiceSettingsPatch(serverListenModel: $0)) }
            }
            if settings.speaks == VoiceProvider.ownServer {
                VoiceNameRow(title: String(localized: "Speaking model"), choices: models.speaking, value: settings.serverSpeakModel ?? "") { save(VoiceSettingsPatch(serverSpeakModel: $0)) }
            }
            if let error {
                RowDivider()
                ErrorMessageView(error) { Task { await load() } }.padding(Space.s)
            }
        }
        .task(id: token) { await load() }
    }

    private func load() async {
        do { models = try await store.api.voiceServerModels(); error = nil } catch {
            models = VoiceServerModels()
            self.error = AcornError.from(error)
        }
    }
}

/// A name out of a list, or typed when the server has no list.
struct VoiceNameRow: View {
    var title: String
    var choices: [String]
    /// "" = the first one the server has.
    var value: String
    var save: (String) -> Void

    var body: some View {
        RowDivider()
        SettingsRow(title: title) {
            if choices.isEmpty {
                VoiceNameField(title: title, none: String(localized: "Automatic"), value: value, save: save)
            } else {
                PopUpPicker(title, selection: Binding(get: { value }, set: { save($0) })) {
                    Text("Automatic").tag("")
                    if !value.isEmpty, !choices.contains(value) { Text(value).tag(value) }
                    ForEach(choices, id: \.self) { Text($0).tag($0) }
                }
            }
        }
    }
}

/// A name that is typed at the end of a settings row, saved when the field is left.
struct VoiceNameField: View {
    var title: String
    /// What an empty field means.
    var none: String
    var value: String
    var save: (String) -> Void
    @State private var text = ""
    @FocusState private var focused: Bool

    var body: some View {
        TextField(title, text: $text, prompt: Text(none))
            .textFieldStyle(.plain).font(.acornCallout).multilineTextAlignment(.trailing).autocorrectionDisabled()
            #if os(iOS)
            .textInputAutocapitalization(.never)
            #endif
            .focused($focused)
            .onSubmit(submit)
            .onChange(of: focused) { _, on in if !on { submit() } }
            .frame(maxWidth: textScaled(220))
            .accessibilityLabel(title)
            .onChange(of: value, initial: true) { _, v in text = v }
    }

    private func submit() {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if t != value { save(t) }
    }
}

/// Says a sentence with the chosen voice, writes it down again, and shows
/// how long each took.
struct VoiceTestRow: View {
    /// Another choice makes the last result old.
    var settings: VoiceSettings
    @Environment(AcornStore.self) private var store
    @State private var trial = Trial.none
    @State private var work: Task<Void, Never>?

    private enum Trial {
        case none, running, done(VoiceTrial), failed(AcornError)
    }

    private var isRunning: Bool { if case .running = trial { true } else { false } }

    var body: some View {
        VStack(spacing: 0) {
            RowDivider()
            SettingsRow(title: String(localized: "Test"), subtitle: result) {
                Button("Test") { run() }
                    .buttonStyle(.acornSecondary(small: true))
                    .disabled(isRunning)
                    .overlay { if isRunning { ProgressView().controlSize(.small) } }
                    .accessibilityLabel(isRunning ? "Testing" : "Test hearing and speaking")
                    .accessibilityIdentifier("settings.voice.test")
            }
            if let problem {
                RowDivider()
                ErrorMessageView(problem).padding(Space.s)
            }
        }
        .onChange(of: settings) { work?.cancel(); trial = .none }
    }

    private var result: String {
        guard case .done(let t) = trial, t.speaking.ok else { return String(localized: "Speaks a sentence and writes it down again.") }
        let spoke = String(localized: "Spoke in \(DurationWords.short(t.speaking.seconds)).")
        guard t.listening.ok else { return spoke }
        return spoke + " " + String(localized: "Heard “\(t.heard ?? "")” in \(DurationWords.short(t.listening.seconds)).")
    }

    private var problem: AcornError? {
        switch trial {
        case .none, .running: return nil
        case .failed(let error): return error
        case .done(let t):
            // Without a sentence there was nothing to hear: one problem, not two.
            let half = t.speaking.ok ? t.listening : t.speaking
            return half.ok ? nil : AcornError(code: "voice_test", message: half.message ?? String(localized: "The test did not work."), hint: half.hint)
        }
    }

    private func run() {
        trial = .running
        work = Task {
            do {
                let t = try await store.api.testVoice()
                // Another choice was made meanwhile: this says nothing about it.
                guard !Task.isCancelled else { return }
                trial = .done(t)
                if let audio = t.audio, t.speaking.ok { SpeechCenter.shared.play(audio) }
            } catch {
                if !Task.isCancelled { trial = .failed(AcornError.from(error)) }
            }
        }
    }
}
