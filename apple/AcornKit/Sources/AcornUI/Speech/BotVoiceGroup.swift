import AcornSpeech
import SwiftUI

/// The voice of one bot, in its settings: for calls and reading aloud with
/// the provider that speaks, and the voice of the device without one.
struct BotVoiceGroup: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @State private var loadedVoices: ProviderVoices?
    @State private var loadError: AcornError?
    @State private var error: AcornError?
    @State private var loaded = false
    private let center = SpeechCenter.shared

    private var voice: BotVoice { bot.voice ?? BotVoice() }
    private var hasKey: Bool { center.info?.canSpeak ?? false }
    private var speaker: String { center.speaker }
    private var maker: String { VoiceProvider.inSentence(speaker) }
    /// The chosen voice, when the provider that speaks has it.
    private var voiceId: String { voice.id(for: speaker) ?? "" }
    /// Nil until those of the provider that speaks are here.
    private var offered: ProviderVoices? { loadedVoices?.provider == speaker ? loadedVoices : nil }
    private var voices: [VoiceOption] { offered?.list ?? [] }

    var body: some View {
        SettingsGroup(String(localized: "Voice"), footer: String(localized: "How \(bot.name) sounds in calls and when you read an answer aloud. Without \(maker), the voice of the device reads.")) {
            SettingsRow(title: maker.capitalizedFirst, subtitle: subtitle) {
                if hasKey, offered?.needsName == true {
                    VoiceNameField(title: String(localized: "Voice in calls and for reading aloud"), none: same, value: voiceId) { pick($0) }
                } else if hasKey {
                    HStack(spacing: Space.s) {
                        if let v = chosen { SampleButton(id: "eleven." + v.id, name: v.name) { center.sample(v, of: speaker, store: store) } }
                        PopUpPicker(String(localized: "Voice in calls and for reading aloud"), selection: Binding(get: { voiceId }, set: { pick($0) })) {
                            Text(same).tag("")
                            if !voiceId.isEmpty, !voices.contains(where: { $0.id == voiceId }) { Text(voice.name ?? String(localized: "Current voice")).tag(voiceId) }
                            ForEach(voices) { v in Text(v.name).tag(v.id) }
                        }
                        .accessibilityIdentifier("bot.voice.eleven")
                    }
                    .holdsChoice()
                }
            }
            RowDivider()
            SettingsRow(title: String(localized: "This device"), subtitle: systemSubtitle) {
                HStack(spacing: Space.s) {
                    if let v = SystemVoice.find(voice.system) { SampleButton(id: "system." + v.id, name: v.name) { center.sample(v, says: bot.name) } }
                    SystemVoicePicker(title: String(localized: "Voice of this device"), none: String(localized: "Same as Settings"), selection: voice.system ?? "", missingName: voice.systemName) { pick($0) }
                }
                .accessibilityIdentifier("bot.voice.system")
                .holdsChoice()
            }
            if let e = error ?? loadError {
                RowDivider()
                ErrorMessageView(e) { error = nil; Task { await loadInfo(); await loadVoices() } }.padding(Space.s)
            }
            SampleProblem(center: center)
            BotOwnNote(what: .voice, bot: bot)
        }
        .task { await loadInfo() }
        .task(id: hasKey ? speaker : nil) { await loadVoices() }
        .onDisappear { center.stopSample() }
    }

    private var chosen: VoiceOption? { voices.first { $0.id == voiceId && ($0.previewUrl != nil || speaker != VoiceProvider.elevenLabs) } }
    private let same = String(localized: "Same as Settings")

    private var subtitle: String? {
        if loaded, center.info == nil { return String(localized: "Not available on this server right now, so this device reads") }
        if center.info?.canSpeak == false { return String(localized: "Set up \(maker) in Settings › Voice to choose one of its voices") }
        if voiceId.isEmpty { return center.info?.settings.voiceNameNow }
        return voices.first { $0.id == voiceId }.flatMap(\.words)
    }

    private var systemSubtitle: String? {
        guard let id = voice.system, !id.isEmpty, SystemVoice.find(id) == nil else { return nil }
        return voice.systemName.map { String(localized: "\($0) is not on this device, so another one reads") } ?? String(localized: "This voice is not on this device, so another one reads")
    }

    private func loadInfo() async {
        await center.loadInfo(store)
        loaded = true
    }

    private func loadVoices() async {
        loadError = nil
        guard hasKey, offered == nil else { return }
        let provider = speaker
        do {
            let voices = try await ProviderVoices.load(of: provider, from: store.api)
            // Another one speaks meanwhile: its own voices are on their way.
            if provider == speaker { loadedVoices = voices }
        } catch {
            if provider == speaker, !Task.isCancelled { loadError = AcornError.from(error) }
        }
    }

    private func pick(_ id: String) {
        let option = voices.first { $0.id == id }
        save(voice.choosing(id, named: option?.name, of: speaker))
        if let option, option.previewUrl != nil { center.stopSample(); center.sample(option, of: speaker, store: store) }
    }

    private func pick(_ s: SystemVoice?) {
        var v = voice
        v.system = s?.id
        v.systemName = s?.name
        save(v)
        if let s { center.stopSample(); center.sample(s, says: bot.name) }
    }

    private func save(_ v: BotVoice) {
        error = nil
        Task { do { try await store.updateBot(bot.id, BotPatch(voice: .some(v.orNil))) } catch { self.error = AcornError.from(error) } }
    }
}
