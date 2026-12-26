import AcornSpeech
import SwiftUI

/// Settings › Voice: the devices, dictation, reading aloud, names and terms,
/// and calls.
struct VoiceSettingsView: View {
    @Environment(AcornStore.self) private var store
    @State private var editingKey = false
    private let center = SpeechCenter.shared

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            AudioDeviceSettings(center: center)
            DictationSettings(center: center)
            ReadingSettings(center: center)
            VoiceTermsGroup(center: center)
            SettingsGroup(String(localized: "Calls"), footer: footer) {
                ProviderRow(name: "ElevenLabs", kind: .elevenlabs, provider: elevenLabs) { editingKey = true }
                if PhoneCalls.isOffered { PhoneCallsRow() }
                VoiceSettingsRows(keyToken: keyToken)
            }
            BotsWithOwn(what: .voice)
        }
        .task { await store.refreshAgents(); await center.loadInfo(store) }
        .sheet(isPresented: $editingKey) { ProviderKeySheet(id: "elevenlabs", kind: .elevenlabs, existing: elevenLabs) }
        .onDisappear { center.stopSample() }
    }

    /// The keys and addresses that calls use.
    private var keyToken: String {
        ["elevenlabs", "openrouter", VoiceProvider.openAI, VoiceProvider.ownServer].map { id in
            let p = store.providers.first { $0.id == id }
            return "\(p?.keyHint ?? "") \(p?.baseUrl ?? "") \(p?.lastError ?? "")"
        }.joined(separator: "|")
    }

    private var footer: String {
        let own = String(localized: "A bot can have a voice of its own in its settings.")
        guard let s = center.info?.settings, s.hears != VoiceProvider.elevenLabs || s.speaks != VoiceProvider.elevenLabs else {
            return String(localized: "Calls hear you and speak with ElevenLabs, for about 30 cents an hour. The key stays on the server.") + " " + own
        }
        let paid = [s.hears, s.speaks].filter { $0 != VoiceProvider.ownServer }.map(VoiceProvider.inSentence)
        guard let one = paid.first else { return String(localized: "Your own server hears you and speaks, so what is said in calls does not go to a speech company.") + " " + own }
        return (paid.count > 1 && paid[1] != one ? String(localized: "\(one) and \(paid[1]) charge your account for calls.") : String(localized: "\(one) charges your account for calls."))
            + " " + String(localized: "Keys stay on the server.") + " " + own
    }
    private var elevenLabs: ProviderInfo? { store.providers.first { $0.id == "elevenlabs" } }
}

/// Plays a few words of a voice; again to stop.
struct SampleButton: View {
    var id: String
    var name: String
    var action: () -> Void
    private let center = SpeechCenter.shared

    var body: some View {
        let on = center.isSampling(id)
        Button(action: action) {
            if on, center.reader.phase == .loading { ProgressView().controlSize(.mini) } else {
                Image(systemName: on ? "stop.fill" : "play.fill")
            }
        }
        .buttonStyle(.acornIcon(size: 26))
        .help(on ? "Stop" : "Hear \(name)")
        .accessibilityLabel(on ? "Stop" : "Hear \(name)")
        .accessibilityIdentifier("voice.sample")
    }
}

/// Why a sample could not be heard, next to the sample.
struct SampleProblem: View {
    var center: SpeechCenter

    var body: some View {
        if let p = center.sampleProblem {
            RowDivider()
            ErrorMessageView(AcornError(p)).padding(Space.s)
        }
    }
}

/// The voices of this device, by language; the user's languages first.
struct SystemVoicePicker: View {
    var title: String
    /// What "" means here.
    var none: String
    var selection: String
    /// The name of a chosen voice that is not on this device.
    var missingName: String?
    var pick: (SystemVoice?) -> Void
    @State private var voices: [SystemVoice] = []

    var body: some View {
        ChoiceMenu(title, value: current) {
            Picker(title, selection: Binding(get: { selection }, set: { id in pick(voices.first { $0.id == id }) })) {
                Text(none).tag("")
                if !selection.isEmpty, !voices.isEmpty, !isHere { Text("\(missingName ?? String(localized: "Another voice")) (not on this device)").tag(selection) }
            }
            .pickerStyle(.inline).labelsHidden()
            ForEach(Self.groups(voices), id: \.name) { g in
                Menu(g.name) {
                    Picker(g.name, selection: Binding(get: { selection }, set: { id in pick(voices.first { $0.id == id }) })) {
                        ForEach(g.voices) { v in Text(Self.label(v)).tag(v.id) }
                    }
                    .pickerStyle(.inline).labelsHidden()
                }
            }
        }
        .task { voices = await SystemVoice.load() }
    }

    private var isHere: Bool { voices.contains { $0.id == selection } }

    private var current: String {
        if selection.isEmpty { return none }
        return voices.first { $0.id == selection }?.name ?? missingName ?? SystemVoice.find(selection)?.name ?? String(localized: "Another voice")
    }

    static func label(_ v: SystemVoice) -> String {
        let country = Locale(identifier: v.language).region.flatMap { Locale.current.localizedString(forRegionCode: $0.identifier) }
        return [v.name, country, quality(v)].compactMap { $0 }.joined(separator: " · ")
    }

    private static func quality(_ v: SystemVoice) -> String? {
        switch v.quality {
        case 3: String(localized: "best (voice)", defaultValue: "best")
        case 2: String(localized: "better (voice)", defaultValue: "better")
        default: nil
        }
    }

    struct Group: Equatable {
        var name: String
        var voices: [SystemVoice]
    }

    static func groups(_ voices: [SystemVoice], preferred: [String] = Locale.preferredLanguages) -> [Group] {
        func base(_ l: String) -> String { Locale(identifier: l).language.languageCode?.identifier ?? l }
        let mine = preferred.map(base)
        let byLanguage = Dictionary(grouping: voices) { base($0.language) }
        return byLanguage.map { code, list in
            (order: mine.firstIndex(of: code) ?? .max, group: Group(name: Locale.current.localizedString(forLanguageCode: code) ?? code, voices: list))
        }
        .sorted { ($0.order, $0.group.name) < ($1.order, $1.group.name) }
        .map(\.group)
    }
}

// MARK: - Devices

private struct AudioDeviceSettings: View {
    var center: SpeechCenter

    var body: some View {
        SettingsGroup(String(localized: "Microphone and speaker"), footer: String(localized: "For calls, dictation and reading aloud on this device. You can also change them during a call.")) {
            row(.input)
            RowDivider()
            row(.output)
            #if os(iOS)
            RowDivider()
            SettingsRow(title: String(localized: "Other speakers"), subtitle: String(localized: "AirPods, AirPlay and more")) {
                AudioRoutePicker(tint: AcornColor.accent).frame(width: textScaled(40), height: textScaled(32))
            }
            #endif
        }
        #if os(iOS)
        .task { center.offerMicrophones() }
        #endif
    }

    private func row(_ d: AudioDirection) -> some View {
        let r = center.devices.resolution(d)
        let missing = r == .missing ? center.devices.choice(d).map { String(localized: "\($0.name) is not connected. Using \(center.devices.usedName(d)) until it is back.") } : nil
        // On Automatic: which one that is now.
        let now = center.devices.choice(d) == nil ? center.devices.usedName(d) : nil
        return SettingsRow(title: AudioDeviceChoices.title(d), subtitle: missing ?? now) {
            ChoiceMenu(AudioDeviceChoices.title(d), value: AudioDeviceChoices.chosen(d, center.devices)) {
                AudioDeviceChoices(d, devices: center.devices).pickerStyle(.inline).labelsHidden()
            }
        }
    }
}

// MARK: - Dictation

private struct DictationSettings: View {
    var center: SpeechCenter
    @State private var languages: [DictationLanguage] = []

    var body: some View {
        SettingsGroup(String(localized: "Dictation"), footer: String(localized: "Your words are written down on this device and go into the message. Nothing is sent until you press Send.")) {
            SettingsRow(title: String(localized: "Language"), subtitle: center.language.isEmpty ? String(localized: "The language of this device: \(DictationLanguage.short(""))") : String(localized: "What you speak when you dictate")) {
                PopUpPicker(String(localized: "Language"), selection: Binding(get: { center.language }, set: { center.language = $0 })) {
                    ForEach(offered) { l in Text(l.name).tag(l.id) }
                }
                .accessibilityIdentifier("settings.dictation.language")
            }
        }
        .task { languages = await DictationLanguage.all(current: center.language) }
    }

    private var offered: [DictationLanguage] { languages.isEmpty ? DictationLanguage.quick(current: center.language) : languages }
}

// MARK: - Reading aloud

private struct ReadingSettings: View {
    var center: SpeechCenter
    /// The voice that reads now: the chosen one or the best one.
    @State private var sampled: SystemVoice?

    var body: some View {
        SettingsGroup(String(localized: "Reading aloud"), footer: String(localized: "Choose Read Aloud on an answer to hear it.")) {
            SettingsRow(title: String(localized: "Read with"), subtitle: explanation) {
                PopUpPicker(String(localized: "Read with"), selection: Binding(get: { center.readsWithDevice }, set: { center.readsWithDevice = $0 })) {
                    Text(maker).tag(false)
                    Text("This device").tag(true)
                }
                .accessibilityIdentifier("settings.reading.with")
            }
            RowDivider()
            SettingsRow(title: String(localized: "Voice of this device"), subtitle: String(localized: "For bots without a voice of their own")) {
                HStack(spacing: Space.s) {
                    if let v = sampled { SampleButton(id: "system." + v.id, name: v.name) { center.sample(v) } }
                    SystemVoicePicker(title: String(localized: "Voice of this device"), none: String(localized: "Automatic"), selection: center.systemVoice) { v in
                        center.systemVoice = v?.id ?? ""
                        if let v { center.stopSample(); center.sample(v) }
                    }
                }
                .accessibilityIdentifier("settings.reading.voice")
                .holdsChoice()
            }
            SampleProblem(center: center)
            RowDivider()
            SettingsRow(title: String(localized: "Speed")) {
                PopUpPicker(String(localized: "Speed"), selection: Binding(get: { center.reader.speed }, set: { center.reader.speed = $0 })) {
                    ForEach(SpeechReader.speeds, id: \.self) { s in Text(ReadingBar.name(s)).tag(s) }
                }
                .accessibilityIdentifier("settings.reading.speed")
            }
        }
        .task(id: center.systemVoice) { sampled = SystemVoice.find(center.systemVoice) ?? SystemVoice.best(for: "", wanted: nil) }
    }

    private var explanation: String {
        if center.readsWithDevice { return String(localized: "Free, and works without a connection") }
        if center.info?.canSpeak == false {
            return center.speaker == VoiceProvider.ownServer ? String(localized: "Your server has no address yet, so this device reads") : String(localized: "There is no \(maker) key, so this device reads")
        }
        return String(localized: "The bot's voice. This device reads when \(VoiceProvider.inSentence(center.speaker)) cannot")
    }
    private var maker: String { VoiceProvider.inSentence(center.speaker).capitalizedFirst }
}

// MARK: - Names and terms

/// Words that speech should know, for hearing and for speaking.
private struct VoiceTermsGroup: View {
    var center: SpeechCenter
    @Environment(AcornStore.self) private var store
    @State private var editing: Edit?

    struct Edit: Identifiable {
        var id: String { term?.id ?? "new" }
        var term: VoiceTerm?
    }

    var body: some View {
        SettingsGroup(String(localized: "Names and terms"), footer: String(localized: "Names of people, companies and products that Acorn should write and say correctly. Your bots' names are known already.")) {
            if !center.termsLoaded, center.termsError == nil {
                SkeletonRows(count: 2, avatar: false)
            } else if center.terms.isEmpty, center.termsError == nil {
                Text("Does Acorn mishear a name? Add it here.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    .groupRow(vertical: Space.s + 4)
            }
            ForEach(Array(center.terms.enumerated()), id: \.element.id) { i, t in
                if i > 0 { RowDivider() }
                Button { editing = Edit(term: t) } label: {
                    SettingsRow(title: t.term, subtitle: Self.words(t)) {
                        RowChevron()
                    }
                }
                .buttonStyle(.acornRow)
                .contextMenu {
                    Button("Edit…", systemImage: "pencil") { editing = Edit(term: t) }
                    Button("Delete", systemImage: "trash", role: .destructive) { delete(t) }
                }
                .accessibilityElement(children: .combine)
                .accessibilityAddTraits(.isButton)
                .accessibilityIdentifier("voice.term")
            }
            if let e = center.termsError {
                ErrorMessageView(e) { Task { await center.loadTerms(store) } }.padding(Space.s)
            }
            RowDivider(inset: 0)
            AddRow(String(localized: "Add a Name or Term")) { editing = Edit() }
            .accessibilityIdentifier("voice.terms.add")
        }
        .task { await center.loadTerms(store) }
        .sheet(item: $editing) { e in VoiceTermSheet(center: center, term: e.term) }
    }

    static func words(_ t: VoiceTerm) -> String? {
        let parts = [t.say.isEmpty ? nil : String(localized: "Said “\(t.say)”"), t.heard.isEmpty ? nil : String(localized: "Often heard as") + " " + t.heard.map { String(localized: "“\($0)”") }.joined(separator: ", ")]
        let words = parts.compactMap { $0 }
        return words.isEmpty ? nil : words.joined(separator: " · ")
    }

    private func delete(_ t: VoiceTerm) {
        Task { do { try await center.delete(t, store) } catch { center.failed(error) } }
    }
}

/// Adds or changes one name.
struct VoiceTermSheet: View {
    var center: SpeechCenter
    var term: VoiceTerm?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var name: String
    @State private var say: String
    @State private var heard: String
    @State private var saving = false
    @State private var error: AcornError?

    init(center: SpeechCenter, term: VoiceTerm?) {
        self.center = center
        self.term = term
        _name = State(initialValue: term?.term ?? "")
        _say = State(initialValue: term?.say ?? "")
        _heard = State(initialValue: term?.heard.joined(separator: ", ") ?? "")
    }

    private var input: VoiceTermInput { VoiceTermInput(term: name, say: say, heard: VoiceTermInput.list(heard)) }

    var body: some View {
        SheetScaffold(term == nil ? String(localized: "New Name or Term") : String(localized: "Edit Name or Term"), size: CGSize(width: 480, height: term == nil ? 440 : 490),
                      confirm: SheetConfirm(String(localized: "Save"), disabled: input.term.isEmpty || saving, action: save)) {
            Form {
                Section {
                    TextField("Written", text: $name, prompt: Text("Kees"))
                        .accessibilityIdentifier("voice.term.name")
                } header: { phoneLabel(String(localized: "Written")) } footer: { Text("This is how Acorn writes it when you speak.") }
                Section {
                    HStack {
                        TextField("Said", text: $say, prompt: Text("Case"))
                            .accessibilityIdentifier("voice.term.say")
                        SampleButton(id: "term", name: input.term.isEmpty ? String(localized: "the name") : input.term) { center.sampleTerm(input) }
                            .disabled(input.term.isEmpty)
                    }
                } header: { phoneLabel(String(localized: "Said")) } footer: { Text("Spell it as it sounds. Leave it empty when voices already say it well.") }
                Section {
                    TextField("Often heard as", text: $heard, prompt: Text("keys, case"))
                        .accessibilityIdentifier("voice.term.heard")
                } header: { phoneLabel(String(localized: "Often heard as")) } footer: { Text("What Acorn writes by mistake, with commas between. It is put right each time, so leave out words you use for something else.") }
                if let error { Section { ErrorMessageView(error) } }
                if let term {
                    Section {
                        Button("Delete", role: .destructive) {
                            Task { do { try await center.delete(term, store); dismiss() } catch { self.error = AcornError.from(error) } }
                        }
                        .tint(AcornColor.rust)
                    }
                }
            }
            .formStyle(.grouped)
            .autocorrectionDisabled()
        }
        .onDisappear { center.stopSample() }
    }

    /// The iPhone shows no names of fields in a form.
    @ViewBuilder private func phoneLabel(_ words: String) -> some View {
        #if os(iOS)
        Text(words)
        #endif
    }

    private func save() {
        saving = true
        error = nil
        Task {
            defer { saving = false }
            do { try await center.save(input, id: term?.id, store); Haptics.success(); dismiss() } catch { self.error = AcornError.from(error) }
        }
    }
}
