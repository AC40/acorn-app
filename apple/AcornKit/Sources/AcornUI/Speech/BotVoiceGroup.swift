import AcornSpeech
import SwiftUI

/// The voice of one bot, in its settings: for calls and reading aloud with
/// ElevenLabs, and the voice of the device where that is not set up.
struct BotVoiceGroup: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @State private var voices: [VoiceOption] = []
    @State private var loadError: AcornError?
    @State private var error: AcornError?
    @State private var loaded = false
    private let center = SpeechCenter.shared

    private var voice: BotVoice { bot.voice ?? BotVoice() }
    private var hasKey: Bool { center.info.map { $0.status.state != .needsKey } ?? false }

    var body: some View {
        SettingsGroup("Voice", footer: "How \(bot.name) sounds in calls and when you read an answer aloud. Without ElevenLabs, the voice of the device reads.") {
            SettingsRow(title: "ElevenLabs", subtitle: subtitle) {
                if hasKey {
                    HStack(spacing: Space.s) {
                        if let v = chosen { SampleButton(id: "eleven." + v.id, name: v.name) { center.sample(v, store: store) } }
                        ChoicePicker("ElevenLabs voice", value: elevenName, selection: Binding(get: { voice.id ?? "" }, set: { pick($0) })) {
                            Text(same).tag("")
                            if let id = voice.id, !id.isEmpty, !voices.contains(where: { $0.id == id }) { Text(voice.name ?? "Current voice").tag(id) }
                            ForEach(voices) { v in Text(v.name).tag(v.id) }
                        }
                        .accessibilityIdentifier("bot.voice.eleven")
                    }
                }
            }
            RowDivider()
            SettingsRow(title: "This device", subtitle: systemSubtitle) {
                HStack(spacing: Space.s) {
                    if let v = SystemVoice.find(voice.system) { SampleButton(id: "system." + v.id, name: v.name) { center.sample(v, says: bot.name) } }
                    SystemVoicePicker(title: "Voice of this device", none: "Same as Settings", selection: voice.system ?? "", missingName: voice.systemName) { pick($0) }
                }
                .accessibilityIdentifier("bot.voice.system")
            }
            if let e = error ?? loadError {
                RowDivider()
                ErrorMessageView(e) { error = nil; Task { await load() } }.padding(Space.s)
            }
            SampleProblem(center: center)
            BotOwnNote(what: .voice, bot: bot)
        }
        .task { await load() }
        .onDisappear { center.stopSample() }
    }

    private var chosen: VoiceOption? { voices.first { $0.id == voice.id && $0.previewUrl != nil } }
    private var elevenName: String {
        guard let id = voice.id, !id.isEmpty else { return same }
        return voices.first { $0.id == id }?.name ?? voice.name ?? "Current voice"
    }
    private let same = "Same as Settings"

    private var subtitle: String? {
        if loaded, center.info == nil { return "Not available on this server right now, so this device reads" }
        if center.info?.status.state == .needsKey { return "Add an ElevenLabs key in Settings › Voice to choose one of its voices" }
        if voice.id?.isEmpty ?? true { return center.info?.settings.voiceName }
        return voices.first { $0.id == voice.id }.flatMap(\.words)
    }

    private var systemSubtitle: String? {
        guard let id = voice.system, !id.isEmpty, SystemVoice.find(id) == nil else { return nil }
        return "\(voice.systemName ?? "This voice") is not on this device, so another one reads"
    }

    private func load() async {
        await center.loadInfo(store)
        loaded = true
        guard hasKey, voices.isEmpty else { return }
        do { voices = try await store.api.voices(); loadError = nil } catch { loadError = AcornError.from(error) }
    }

    private func pick(_ id: String) {
        var v = voice
        let option = voices.first { $0.id == id }
        v.id = id.isEmpty ? nil : id
        v.name = option?.name
        save(v)
        if let option, option.previewUrl != nil { center.stopSample(); center.sample(option, store: store) }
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
