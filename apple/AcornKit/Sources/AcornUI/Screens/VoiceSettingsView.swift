import AcornSpeech
import SwiftUI

/// The voice mode choices (Settings › Voice): the
/// ElevenLabs voice, the model, who does the talking, the language, the speed
/// and whether the user can interrupt the bot. Stored on the server (`/api/voice/settings`), so
/// every device uses the same voice.
struct VoiceSettingsRows: View {
    @Environment(AcornStore.self) private var store
    /// Changes when the ElevenLabs key changes, to load again.
    var keyToken: String

    @State private var info: VoiceInfo?
    @State private var voices: [VoiceOption] = []
    @State private var speed: Double = 1
    @State private var error: AcornError?
    @State private var editingWords = false
    @State private var addingKey = false
    private let center = SpeechCenter.shared

    struct Language: Hashable {
        var code: String
        var name: String
        init(_ code: String, _ name: String) {
            self.code = code
            self.name = name
        }
    }

    static let languages: [Language] = [
        .init("", "Detect"), .init("en", "English"), .init("de", "German"), .init("fr", "French"), .init("es", "Spanish"),
        .init("it", "Italian"), .init("pt", "Portuguese"), .init("nl", "Dutch"), .init("pl", "Polish"), .init("sv", "Swedish"),
        .init("da", "Danish"), .init("no", "Norwegian"), .init("fi", "Finnish"), .init("cs", "Czech"), .init("tr", "Turkish"),
        .init("ru", "Russian"), .init("uk", "Ukrainian"), .init("ar", "Arabic"), .init("hi", "Hindi"), .init("ja", "Japanese"),
        .init("ko", "Korean"), .init("zh", "Chinese"),
    ]

    var body: some View {
        Group {
            if let info {
                statusRow(info.status)
                if info.status.state != .needsKey { choices(info) }
            } else if error == nil {
                SkeletonRows(count: 2, avatar: false)
            }
            if let error {
                RowDivider()
                ErrorMessageView(error) { Task { await load() } }.padding(Space.s)
            }
        }
        .task(id: keyToken) { await load() }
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
            SettingsRow(icon: "hourglass", iconTint: AcornColor.amber, title: "The server is setting up voice mode",
                        subtitle: s.detail ?? s.message ?? "This takes a few minutes the first time.") {
                ProgressView().controlSize(.small)
            }
            .task { try? await Task.sleep(for: .seconds(5)); await load() }
        case .error, .unavailable:
            RowDivider()
            SettingsRow(icon: "exclamationmark.triangle.fill", iconTint: AcornColor.rust,
                        title: s.message ?? "Voice mode does not work on the server",
                        subtitle: s.hint ?? s.detail)
        }
    }

    @ViewBuilder
    private func choices(_ info: VoiceInfo) -> some View {
        RowDivider()
        SettingsRow(title: "Voice", subtitle: voiceSubtitle(info.settings)) {
            HStack(spacing: Space.s) {
                if let v = voices.first(where: { $0.id == info.settings.voiceId }), v.previewUrl != nil {
                    previewButton(v)
                }
                ChoicePicker("Voice", value: voices.first { $0.id == info.settings.voiceId }?.name ?? info.settings.voiceName ?? "Current voice", selection: Binding(get: { info.settings.voiceId },
                                                   set: { id in pickVoice(id) })) {
                    if !voices.contains(where: { $0.id == info.settings.voiceId }) {
                        Text(info.settings.voiceName ?? "Current voice").tag(info.settings.voiceId)
                    }
                    ForEach(voices) { v in Text(v.name).tag(v.id) }
                }
                .accessibilityIdentifier("settings.voice.voice")
            }
        }
        RowDivider()
        SettingsRow(title: "Model", subtitle: info.models.first { $0.id == info.settings.model }?.description) {
            ChoicePicker("Model", value: info.models.first { $0.id == info.settings.model }?.name ?? info.settings.model, selection: Binding(get: { info.settings.model },
                                               set: { save(VoiceSettingsPatch(model: $0)) })) {
                ForEach(info.models) { m in Text(m.name).tag(m.id) }
            }
            .accessibilityIdentifier("settings.voice.model")
        }
        talkerRow(info)
        answerRows(info)
        RowDivider()
        SettingsRow(title: "Language", subtitle: "What you speak. If it hears the wrong language, pick yours.") {
            ChoicePicker("Language", value: languageName(info.settings.language ?? ""), selection: Binding(get: { info.settings.language ?? "" },
                                                  set: { save(VoiceSettingsPatch(language: $0)) })) {
                ForEach(languageChoices(current: info.settings.language ?? ""), id: \.code) { l in Text(l.name).tag(l.code) }
            }
            .accessibilityIdentifier("settings.voice.language")
        }
        secondLanguageRow(info.settings)
        RowDivider()
        SettingsRow(title: "Speed", subtitle: String(format: "%.2f×", speed)) {
            Slider(value: $speed, in: 0.8...1.2, step: 0.05) { editing in
                if !editing, abs(speed - info.settings.speed) > 0.001 { save(VoiceSettingsPatch(speed: speed)) }
            }
            .frame(width: textScaled(160))
            .tint(AcornColor.moss)
            .accessibilityIdentifier("settings.voice.speed")
        }
        RowDivider()
        SettingsRow(title: "Let me interrupt", subtitle: "Speak while the bot talks and it stops to listen.") {
            Toggle("Let me interrupt", isOn: Binding(get: { info.settings.interruptions },
                                                     set: { save(VoiceSettingsPatch(interruptions: $0)) }))
                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                .accessibilityIdentifier("settings.voice.interruptions")
        }
    }

    /// With two languages recognition listens for these and no other.
    @ViewBuilder
    private func secondLanguageRow(_ s: VoiceSettings) -> some View {
        if let second = s.secondLanguage, let first = s.language, !first.isEmpty {
            RowDivider()
            SettingsRow(title: "Second language", subtitle: "Bots listen for these two languages and no other.") {
                ChoicePicker("Second language", value: second.isEmpty ? "None" : languageName(second),
                             selection: Binding(get: { second }, set: { save(VoiceSettingsPatch(secondLanguage: $0)) })) {
                    Text("None").tag("")
                    ForEach(languageChoices(current: second).filter { !$0.code.isEmpty && $0.code != first }, id: \.code) { l in Text(l.name).tag(l.code) }
                }
                .accessibilityIdentifier("settings.voice.secondLanguage")
            }
        }
    }

    /// Who does the talking. Servers without talkers do not send any.
    @ViewBuilder
    private func talkerRow(_ info: VoiceInfo) -> some View {
        let usable = info.talkers.filter(\.available)
        if !info.talkers.isEmpty {
            RowDivider()
            if usable.isEmpty {
                SettingsRow(title: "Quick replies",
                            subtitle: "With an OpenRouter key, a fast model talks and your bot works in the background. Without one, each answer takes several seconds.") {
                    Button("Add Key…") { addingKey = true }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Add the OpenRouter key")
                }
            } else {
                SettingsRow(title: "Who talks", subtitle: talkerSubtitle(info)) {
                    ChoicePicker("Who talks", value: talkerName(info, usable), selection: Binding(get: { talkerChoice(info) },
                                                           set: { save(VoiceSettingsPatch(talker: $0)) })) {
                        Text("Automatic").tag("")
                        ForEach(usable) { t in Text(t.name).tag(t.id) }
                        Text("Only the bot itself").tag(VoiceTalker.off)
                    }
                    .accessibilityIdentifier("settings.voice.talker")
                }
            }
        }
    }

    /// When a bot answers, and what it answers to. Older servers do not send these.
    @ViewBuilder
    private func answerRows(_ voice: VoiceInfo) -> some View {
        let s = voice.settings
        if let answer = s.answer {
            let byName = answer == VoiceSettings.answerName
            RowDivider()
            SettingsRow(title: "When a bot answers",
                        subtitle: byName ? (voice.followsTalk == false ? "Say its name each time. What you say to others, it only hears."
                                                                       : "Say its name to start talking. When you turn to somebody else, it only listens again.")
                                         : "To listen quietly, tell the bot, or use the button on the right during a call.") {
                ChoicePicker("When a bot answers", value: byName ? "Only by name" : "Always", selection: Binding(get: { byName ? VoiceSettings.answerName : VoiceSettings.answerAll },
                                                     set: { save(VoiceSettingsPatch(answer: $0)) })) {
                    Text("Always").tag(VoiceSettings.answerAll)
                    Text("Only by name").tag(VoiceSettings.answerName)
                }
                .accessibilityIdentifier("settings.voice.answer")
            }
            // Without any key for a fast model, "Quick replies" offers this one.
            if byName, voice.followsTalk == false, voice.talkers.contains(where: \.available) {
                RowDivider()
                SettingsRow(title: "Talk without the name", subtitle: "With an OpenRouter key, one call by name starts a conversation.") {
                    Button("Add Key…") { addingKey = true }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Add the OpenRouter key")
                }
            }
            RowDivider()
            Button { editingWords = true } label: {
                SettingsRow(title: "Call words", subtitle: Self.words(s.callWords ?? [])) { RowChevron() }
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
        words.isEmpty ? "Every bot answers to its own name"
            : "Every bot answers to its own name and to " + words.map { "“\($0)”" }.formatted(.list(type: .or).locale(Locale(identifier: "en_US")))
    }

    /// The saved choice, or Automatic when it cannot be used (any more).
    private func talkerChoice(_ info: VoiceInfo) -> String {
        let id = info.settings.talker ?? ""
        return id == VoiceTalker.off || info.talkers.contains { $0.id == id && $0.available } ? id : ""
    }

    private func talkerName(_ info: VoiceInfo, _ usable: [VoiceTalker]) -> String {
        let id = talkerChoice(info)
        return id.isEmpty ? "Automatic" : usable.first { $0.id == id }?.name ?? "Only the bot itself"
    }

    private func talkerSubtitle(_ info: VoiceInfo) -> String {
        if talkerChoice(info) == VoiceTalker.off { return "Your bot answers each sentence itself. This takes several seconds." }
        return "A fast model talks as your bot. The bot does the real work in the background."
    }

    private func previewButton(_ v: VoiceOption) -> some View {
        SampleButton(id: "eleven." + v.id, name: v.name) { center.sample(v, store: store) }
    }

    private func voiceSubtitle(_ s: VoiceSettings) -> String? {
        voices.first { $0.id == s.voiceId }.flatMap(\.words)
    }

    private func languageName(_ code: String) -> String { languageChoices(current: code).first { $0.code == code }?.name ?? code }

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
            error = nil
            if i.status.state != .needsKey, voices.isEmpty {
                voices = (try? await store.api.voices()) ?? []
            }
        } catch {
            self.error = AcornError.from(error)
        }
    }

    private func pickVoice(_ id: String) {
        guard let v = voices.first(where: { $0.id == id }) else { return }
        save(VoiceSettingsPatch(voiceId: v.id, voiceName: v.name))
        if v.previewUrl != nil, !center.isSampling("eleven." + v.id) { center.sample(v, store: store) }
    }

    private func save(_ patch: VoiceSettingsPatch) {
        Task {
            do {
                let s = try await store.api.saveVoiceSettings(patch)
                info?.settings = s
                if let info { center.set(info) }
                speed = s.speed
                error = nil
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
        SheetScaffold("Call Words", size: CGSize(width: 480, height: 300),
                      confirm: SheetConfirm("Save", disabled: saving, action: submit)) {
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
            return (["Your voice"] + words).joined(separator: " · ")
        }
        return words.isEmpty ? nil : words.joined(separator: " · ").capitalizedFirst
    }
}
