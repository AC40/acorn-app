import AcornSpeech
import SwiftUI

/// The voice mode choices (Settings › Voice):
/// who hears and speaks, the voice, the model, who does the talking, the language, the speed
/// and whether the user can interrupt the bot. Stored on the server (`/api/voice/settings`), so
/// every device uses the same voice.
struct VoiceSettingsRows: View {
    @Environment(AcornStore.self) private var store
    /// Changes when a key or an address changes, to load again.
    var keyToken: String

    @State private var info: VoiceInfo?
    @State private var loadedVoices: ProviderVoices?
    /// The key or address they came with.
    @State private var voicesToken = ""
    @State private var speed: Double = 1
    @State private var error: AcornError?
    @State private var attempt = 0
    @State private var editingWords = false
    @State private var addingKey = false
    private let center = SpeechCenter.shared

    /// Those of another provider do not fit.
    private var offered: ProviderVoices? { loadedVoices?.provider == info?.settings.speaks ? loadedVoices : nil }
    private var voices: [VoiceOption] { offered?.list ?? [] }

    struct Language: Hashable {
        var code: String
        var name: String
        init(_ code: String, _ name: String) {
            self.code = code
            self.name = name
        }
    }

    static let languages: [Language] = [
        .init("", String(localized: "Detect")), .init("en", String(localized: "English")), .init("de", String(localized: "German")), .init("fr", String(localized: "French")), .init("es", String(localized: "Spanish")),
        .init("it", String(localized: "Italian")), .init("pt", String(localized: "Portuguese")), .init("nl", String(localized: "Dutch")), .init("pl", String(localized: "Polish")), .init("sv", String(localized: "Swedish")),
        .init("da", String(localized: "Danish")), .init("no", String(localized: "Norwegian")), .init("fi", String(localized: "Finnish")), .init("cs", String(localized: "Czech")), .init("tr", String(localized: "Turkish")),
        .init("ru", String(localized: "Russian")), .init("uk", String(localized: "Ukrainian")), .init("ar", String(localized: "Arabic")), .init("hi", String(localized: "Hindi")), .init("ja", String(localized: "Japanese")),
        .init("ko", String(localized: "Korean")), .init("zh", String(localized: "Chinese")),
    ]

    var body: some View {
        Group {
            if let info {
                if !info.providers.isEmpty { VoiceProviderRows(info: info, save: save) }
                statusRow(info.status)
                if info.status.state != .needsKey { choices(info) }
            } else if error == nil {
                SkeletonRows(count: 2, avatar: false)
            }
            if let error {
                RowDivider()
                ErrorMessageView(error) { attempt += 1 }.padding(Space.s)
            }
        }
        .task(id: "\(attempt) \(keyToken)") {
            await load()
            while info?.status.state == .settingUp {
                do { try await Task.sleep(for: .seconds(5)) } catch { return }
                await load()
            }
        }
        .sheet(isPresented: $addingKey) { ProviderKeySheet(id: "openrouter", kind: .openrouter, existing: store.providers.first { $0.id == "openrouter" }) }
    }

    // MARK: Rows

    @ViewBuilder
    private func statusRow(_ s: VoiceStatus) -> some View {
        switch s.state {
        case .ready:
            EmptyView()
        case .needsKey:
            EmptyView()
        case .settingUp:
            RowDivider()
            SettingsRow(icon: "hourglass", iconTint: AcornColor.amber, title: String(localized: "The server is setting up voice mode"),
                        subtitle: s.detail ?? s.message ?? String(localized: "This takes a few minutes the first time.")) {
                ProgressView().controlSize(.small)
            }
        case .error, .unavailable:
            RowDivider()
            SettingsRow(icon: "exclamationmark.triangle.fill", iconTint: AcornColor.rust,
                        title: s.message ?? String(localized: "Voice mode does not work on the server"),
                        subtitle: s.hint ?? s.detail)
        }
    }

    @ViewBuilder
    private func choices(_ info: VoiceInfo) -> some View {
        let chosen = info.settings.voiceNow
        if [info.settings.hears, info.settings.speaks].contains(VoiceProvider.ownServer) {
            VoiceServerModelRows(settings: info.settings, token: keyToken, save: save)
        }
        if offered?.needsName ?? (info.settings.speaks == VoiceProvider.ownServer) {
            VoiceNameRow(title: String(localized: "Voice"), choices: [], value: chosen) { save(VoiceSettingsPatch(serverVoice: $0)) }
        } else {
            RowDivider()
            SettingsRow(title: String(localized: "Voice"), subtitle: voiceSubtitle(info.settings)) {
                HStack(spacing: Space.s) {
                    if let v = voices.first(where: { $0.id == chosen }), v.previewUrl != nil || info.settings.speaks != VoiceProvider.elevenLabs {
                        SampleButton(id: "eleven." + v.id, name: v.name) { center.sample(v, of: info.settings.speaks, store: store) }
                    }
                    PopUpPicker(String(localized: "Voice"), selection: Binding(get: { chosen },
                                                       set: { id in pickVoice(id) })) {
                        if !voices.contains(where: { $0.id == chosen }) {
                            Text(voiceTitle(info.settings)).tag(chosen)
                        }
                        ForEach(voices) { v in Text(v.name).tag(v.id) }
                    }
                    .accessibilityIdentifier("settings.voice.voice")
                }
                .holdsChoice()
            }
        }
        if info.settings.speaks == VoiceProvider.elevenLabs { modelRow(info) }
        VoiceTestRow(settings: info.settings)
        talkerRow(info)
        answerRows(info)
        RowDivider()
        SettingsRow(title: String(localized: "Language"), subtitle: String(localized: "What you speak. If it hears the wrong language, pick yours.")) {
            PopUpPicker(String(localized: "Language"), selection: Binding(get: { info.settings.language ?? "" },
                                                  set: { save(VoiceSettingsPatch(language: $0)) })) {
                ForEach(languageChoices(current: info.settings.language ?? ""), id: \.code) { l in Text(l.name).tag(l.code) }
            }
            .accessibilityIdentifier("settings.voice.language")
        }
        secondLanguageRow(info.settings)
        RowDivider()
        SettingsRow(title: String(localized: "Speed"), subtitle: speed.formatted(.number.precision(.fractionLength(2)).locale(.appNumbers)) + "×") {
            Slider(value: $speed, in: 0.8...1.2, step: 0.05) { editing in
                if !editing, abs(speed - info.settings.speed) > 0.001 { save(VoiceSettingsPatch(speed: speed)) }
            }
            .frame(width: textScaled(160))
            .tint(AcornColor.moss)
            .accessibilityIdentifier("settings.voice.speed")
        }
        RowDivider()
        SettingsRow(title: String(localized: "Let me interrupt"), subtitle: String(localized: "Speak while the bot talks and it stops to listen.")) {
            Toggle("Let me interrupt", isOn: Binding(get: { info.settings.interruptions },
                                                     set: { save(VoiceSettingsPatch(interruptions: $0)) }))
                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                .accessibilityIdentifier("settings.voice.interruptions")
        }
        if let print = info.voicePrint { VoicePrintRow(print: print) { self.info?.voicePrint = $0 } }
    }

    /// The models of ElevenLabs.
    @ViewBuilder
    private func modelRow(_ info: VoiceInfo) -> some View {
        RowDivider()
        SettingsRow(title: String(localized: "Model"), subtitle: info.models.first { $0.id == info.settings.model }?.description) {
            PopUpPicker(String(localized: "Model"), selection: Binding(get: { info.settings.model },
                                               set: { save(VoiceSettingsPatch(model: $0)) })) {
                if !info.models.contains(where: { $0.id == info.settings.model }) { Text(info.settings.model).tag(info.settings.model) }
                ForEach(info.models) { m in Text(m.name).tag(m.id) }
            }
            .accessibilityIdentifier("settings.voice.model")
        }
    }

    /// With two languages recognition listens for these and no other.
    @ViewBuilder
    private func secondLanguageRow(_ s: VoiceSettings) -> some View {
        if let second = s.secondLanguage, let first = s.language, !first.isEmpty {
            RowDivider()
            SettingsRow(title: String(localized: "Second language"), subtitle: String(localized: "Bots listen for these two languages and no other.")) {
                PopUpPicker(String(localized: "Second language"), selection: Binding(get: { second }, set: { save(VoiceSettingsPatch(secondLanguage: $0)) })) {
                    Text("None").tag("")
                    ForEach(languageChoices(current: second).filter { !$0.code.isEmpty && $0.code != first }, id: \.code) { l in Text(l.name).tag(l.code) }
                }
                .accessibilityIdentifier("settings.voice.secondLanguage")
            }
        }
    }

    /// Who does the talking.
    @ViewBuilder
    private func talkerRow(_ info: VoiceInfo) -> some View {
        let usable = info.talkers.filter(\.available)
        RowDivider()
        if usable.isEmpty {
            SettingsRow(title: String(localized: "Quick replies"),
                        subtitle: String(localized: "With an OpenRouter key, a fast model talks and your bot works in the background. Without one, each answer takes several seconds.")) {
                Button("Add Key…") { addingKey = true }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Add the OpenRouter key")
            }
        } else {
            SettingsRow(title: String(localized: "Who talks"), subtitle: talkerSubtitle(info)) {
                PopUpPicker(String(localized: "Who talks"), selection: Binding(get: { talkerChoice(info) },
                                                                              set: { save(VoiceSettingsPatch(talker: $0)) })) {
                    Text("Automatic").tag("")
                    ForEach(usable) { t in Text(t.name).tag(t.id) }
                    Text("Only the bot itself").tag(VoiceTalker.off)
                }
                .accessibilityIdentifier("settings.voice.talker")
            }
        }
    }

    /// When a bot answers, and what it answers to. A server of version 0.2.0 does not send these.
    @ViewBuilder
    private func answerRows(_ voice: VoiceInfo) -> some View {
        let s = voice.settings
        if let answer = s.answer {
            let byName = answer == VoiceSettings.answerName
            RowDivider()
            SettingsRow(title: String(localized: "When a bot answers"),
                        subtitle: byName ? (voice.followsTalk == false ? String(localized: "Say its name each time. What you say to others, it only hears.")
                                                                       : String(localized: "Say its name to start talking. When you turn to somebody else, it only listens again."))
                                         : String(localized: "To listen quietly, tell the bot, or use the button on the right during a call.")) {
                PopUpPicker(String(localized: "When a bot answers"), selection: Binding(get: { byName ? VoiceSettings.answerName : VoiceSettings.answerAll },
                                                     set: { save(VoiceSettingsPatch(answer: $0)) })) {
                    Text("Always").tag(VoiceSettings.answerAll)
                    Text("Only by name").tag(VoiceSettings.answerName)
                }
                .accessibilityIdentifier("settings.voice.answer")
            }
            // Without any key for a fast model, "Quick replies" offers this one.
            if byName, voice.followsTalk == false, voice.talkers.contains(where: \.available) {
                RowDivider()
                SettingsRow(title: String(localized: "Talk without the name"), subtitle: String(localized: "With an OpenRouter key, one call by name starts a conversation.")) {
                    Button("Add Key…") { addingKey = true }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Add the OpenRouter key")
                }
            }
            RowDivider()
            Button { editingWords = true } label: {
                SettingsRow(title: String(localized: "Call words"), subtitle: Self.words(s.callWords ?? [])) { RowChevron() }
            }
            .buttonStyle(.acornRow)
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isButton)
            .accessibilityIdentifier("settings.voice.callWords")
            .sheet(isPresented: $editingWords) {
                CallWordsSheet(words: s.callWords ?? []) { words in
                    let saved = try await store.api.saveVoiceSettings(VoiceSettingsPatch(callWords: words))
                    info?.settings = saved
                    if let info { center.set(info) }
                }
            }
        }
    }

    static func words(_ words: [String]) -> String {
        words.isEmpty ? String(localized: "Every bot answers to its own name")
            : String(localized: "Every bot answers to its own name and to \(words.map { String(localized: "“\($0)”") }.formatted(.list(type: .or).locale(.app)))")
    }

    /// The saved choice, or Automatic when it cannot be used (any more).
    private func talkerChoice(_ info: VoiceInfo) -> String {
        let id = info.settings.talker ?? ""
        return id == VoiceTalker.off || info.talkers.contains { $0.id == id && $0.available } ? id : ""
    }

    private func talkerSubtitle(_ info: VoiceInfo) -> String {
        if talkerChoice(info) == VoiceTalker.off { return String(localized: "Your bot answers each sentence itself. This takes several seconds.") }
        return String(localized: "A fast model talks as your bot. The bot does the real work in the background.")
    }

    private func voiceSubtitle(_ s: VoiceSettings) -> String? {
        voices.first { $0.id == s.voiceNow }.flatMap(\.words)
    }

    private func voiceTitle(_ s: VoiceSettings) -> String {
        voices.first { $0.id == s.voiceNow }?.name ?? s.voiceNameNow ?? (s.voiceNow.isEmpty ? String(localized: "Automatic") : String(localized: "Current voice"))
    }

    private func languageChoices(current: String) -> [Language] {
        var list = Self.languages
        if !list.contains(where: { $0.code == current }) { list.append(Language(current, current.uppercased())) }
        return list
    }

    // MARK: Actions

    private func load() async {
        do {
            let i = try await store.api.voiceInfo()
            info = i
            center.set(i)
            speed = i.settings.speed
            if loadedVoices?.provider != i.settings.speaks || voicesToken != keyToken { loadedVoices = nil }
            if i.status.state != .needsKey, loadedVoices == nil {
                do {
                    let voices = try await ProviderVoices.load(of: i.settings.speaks, from: store.api)
                    // Another one was chosen meanwhile: its own voices may be here already.
                    guard info?.settings.speaks == voices.provider else { return }
                    loadedVoices = voices
                    voicesToken = keyToken
                } catch where i.settings.speaks == VoiceProvider.ownServer {
                    // The row of its models says why it does not answer.
                }
            }
            error = nil
        } catch {
            guard !Task.isCancelled else { return }
            self.error = AcornError.from(error)
        }
    }

    private func pickVoice(_ id: String) {
        guard let v = voices.first(where: { $0.id == id }), let speaks = info?.settings.speaks else { return }
        save(VoiceSettingsPatch(voice: v, of: speaks))
        // A free recording plays at once; the button plays one that costs.
        if v.previewUrl != nil, !center.isSampling("eleven." + v.id) { center.sample(v, of: speaks, store: store) }
    }

    private func save(_ patch: VoiceSettingsPatch) {
        Task {
            do {
                let s = try await store.api.saveVoiceSettings(patch)
                info?.settings = s
                if let info { center.set(info) }
                speed = s.speed
                error = nil
                if patch.changesProvider { await load() } // another status, other voices
            } catch {
                self.error = AcornError.from(error)
                if let info { speed = info.settings.speed }
            }
        }
    }
}

/// The words that call a bot besides its name.
struct CallWordsSheet: View {
    var save: ([String]) async throws -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var text: String
    @State private var saving = false
    @State private var error: AcornError?

    init(words: [String], save: @escaping ([String]) async throws -> Void) {
        self.save = save
        _text = State(initialValue: words.joined(separator: ", "))
    }

    var body: some View {
        SheetScaffold(String(localized: "Call Words"), size: CGSize(width: 480, height: 300),
                      confirm: SheetConfirm(String(localized: "Save"), disabled: saving, action: submit)) {
            Form {
                Section {
                    TextField("Call words", text: $text, prompt: Text("Acorn, computer"))
                        .onSubmit(submit)
                        .accessibilityIdentifier("voice.callWords")
                } footer: {
                    Text("Up to five, with commas between. Choose words of 3 to 20 letters that you do not use for something else. A bot always answers to its own name.")
                }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
            .autocorrectionDisabled()
        }
    }

    private func submit() {
        guard !saving else { return }
        saving = true
        error = nil
        Task {
            defer { saving = false }
            do {
                try await save(VoiceTermInput.list(text))
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
        }
    }
}

extension VoiceOption {
    /// "American · Female · Young", or that it is the user's own voice.
    var words: String? {
        let words = [labels["accent"], labels["gender"], labels["age"], labels["descriptive"] ?? labels["description"]]
            .compactMap { $0?.replacingOccurrences(of: "_", with: " ") }
            .filter { !$0.isEmpty }
        if category == "cloned" || category == "generated" || category == "professional" {
            return ([String(localized: "Your voice")] + words).joined(separator: " · ")
        }
        return words.isEmpty ? nil : words.joined(separator: " · ").capitalizedFirst
    }
}
