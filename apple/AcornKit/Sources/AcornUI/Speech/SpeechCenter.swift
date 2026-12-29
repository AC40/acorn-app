import AcornSpeech
import SwiftUI

@MainActor
@Observable
public final class SpeechCenter {
    public static let shared = SpeechCenter()

    public let devices: AudioDevices
    public let dictation: Dictation
    public let reader: SpeechReader

    public private(set) var terms: [VoiceTerm] = []
    public private(set) var termsLoaded = false
    public private(set) var termsError: AcornError?

    public private(set) var info: VoiceInfo?
    var speaker: String { info?.settings.speaks ?? VoiceProvider.elevenLabs }

    public var language: String { didSet { defaults.set(language, forKey: Self.languageKey) } }
    public var readsWithDevice: Bool { didSet { defaults.set(readsWithDevice, forKey: Self.deviceKey) } }
    public var systemVoice: String { didSet { defaults.set(systemVoice, forKey: Self.systemKey) } }

    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var server: String?
    @ObservationIgnored private var infoAt = Date.distantPast
    @ObservationIgnored private var refused: (until: Date, error: AcornError)?

    private static let languageKey = "acorn.dictation.language"
    private static let deviceKey = "acorn.read.device"
    private static let systemKey = "acorn.read.systemVoice"

    #if os(macOS)
    public nonisolated static func warmUp() { SystemAudioHardware.warmUp() }
    #endif

    init(devices: AudioDevices = .shared, defaults: UserDefaults = .standard) {
        self.devices = devices
        self.defaults = defaults
        dictation = Dictation(devices: devices)
        reader = SpeechReader(devices: devices, defaults: defaults)
        language = defaults.string(forKey: Self.languageKey) ?? ""
        readsWithDevice = defaults.bool(forKey: Self.deviceKey)
        systemVoice = defaults.string(forKey: Self.systemKey) ?? ""
        #if os(iOS)
        stopsDictationInBackground = NotificationCenter.default.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { if let self { Task { await self.stopDictation() } } }
        }
        #endif
    }

    #if os(iOS)
    @ObservationIgnored private var stopsDictationInBackground: (any NSObjectProtocol)?
    #endif

    @ObservationIgnored var beforeOwnSound: () -> Void = {}

    public func quiet() {
        cancelDictation()
        reader.stop()
    }

    private func use(_ store: AcornStore) {
        guard server != store.account.id else { return }
        server = store.account.id
        info = nil
        infoAt = .distantPast
        refused = nil
        termsError = nil
        let saved = defaults.data(forKey: termsKey).flatMap { try? AcornJSON.decoder.decode([VoiceTerm].self, from: $0) }
        terms = saved ?? []
        termsLoaded = saved != nil
    }

    private var termsKey: String { "acorn.speech.terms.\(server ?? "")" }

    func loadTerms(_ store: AcornStore) async {
        use(store)
        do { set(try await store.api.voiceTerms(), from: store) } catch {
            if server == store.account.id { termsError = AcornError.from(error) }
        }
    }

    func save(_ input: VoiceTermInput, id: String?, _ store: AcornStore) async throws {
        _ = try await store.api.saveVoiceTerm(id, input)
        await loadTerms(store)
    }

    func delete(_ term: VoiceTerm, _ store: AcornStore) async throws {
        try await store.api.deleteVoiceTerm(term.id)
        set(terms.filter { $0.id != term.id }, from: store)
    }

    func failed(_ error: any Error) { termsError = AcornError.from(error) }

    private func set(_ list: [VoiceTerm], from store: AcornStore) {
        guard server == store.account.id else { return }
        terms = list
        termsLoaded = true
        termsError = nil
        defaults.set(try? AcornJSON.encoder.encode(list), forKey: termsKey)
    }

    var spokenTerms: [SpokenTerm] { terms.map { SpokenTerm(term: $0.term, say: $0.say, heard: $0.heard) } }

    @ObservationIgnored private var starting: Task<Void, Never>?

    func dictate(_ store: AcornStore, onText: @escaping (String) -> Void, onEnd: @escaping (SpeechProblem?) -> Void) {
        cancelDictation()
        reader.stop()
        beforeOwnSound()
        use(store)
        dictation.dismissProblem()
        dictation.onText = onText
        dictation.onEnd = { [weak dictation] in onEnd(dictation?.problem) }
        let known = termsLoaded, load = Task { await loadTerms(store) }
        starting = Task {
            if !known {
                let limit = Task { try? await Task.sleep(for: .milliseconds(800)) }
                Task { await load.value; limit.cancel() }
                await limit.value
            }
            guard !Task.isCancelled else { return }
            starting = nil
            await dictation.start(language: language.isEmpty ? nil : language, terms: spokenTerms, names: ["Acorn"] + store.bots.map(\.name))
        }
    }

    func stopDictation() async {
        if starting != nil { cancelDictation() } else { await dictation.stop() }
    }

    func cancelDictation() {
        guard let starting else { return dictation.cancel() }
        starting.cancel()
        self.starting = nil
        dictation.onEnd?()
    }

    static let samplePrefix = "sample:"

    public var reading: String? { reader.item.flatMap { $0.hasPrefix(Self.samplePrefix) ? nil : $0 } }

    func read(_ item: Item, bot: Bot, store: AcornStore) {
        if reader.item == item.id, reader.isActive {
            reader.toggle()
            return
        }
        cancelDictation()
        beforeOwnSound()
        use(store)
        if !termsLoaded { Task { await loadTerms(store) } }
        let author = item.author.type == .bot ? item.author.id.flatMap { store.bot($0) } ?? bot : bot
        sampled = false
        reader.read(item.text ?? "", item: item.id, title: author.name, voice: voice(for: author, store: store))
    }

    private func voice(for bot: Bot, store: AcornStore) -> SpeechVoice {
        let own = bot.voice?.system ?? ""
        let system = own.isEmpty ? systemVoice : own
        var v = SpeechVoice(system: system.isEmpty ? nil : system, terms: spokenTerms)
        if !readsWithDevice {
            let id = store.bot(bot.id)?.id, voice = bot.voice
            v.server = { [weak self] text in
                guard let self else { throw CancellationError() }
                return try await self.speech(text, botId: id, voice: voice, store: store)
            }
        }
        return v
    }

    private func speech(_ text: String, botId: String?, voice: BotVoice?, store: AcornStore) async throws -> SpeechVoice.Sound {
        if info == nil || Date.now.timeIntervalSince(infoAt) > 300 { await loadInfo(store) }
        guard let info, info.canSpeak, info.status.state != .unavailable else { throw SpeechVoice.NoServerVoice() }
        if let refused, refused.until > .now { throw refused.error }
        do {
            let data = try await store.api.speech(text: text, botId: botId)
            refused = nil
            let own = voice?.id(for: info.settings.speaks) != nil
            return .init(data: data, name: own ? voice?.name : info.settings.voiceNameNow, maker: Self.maker(info.settings.speaks))
        } catch let error as AcornError {
            if ["elevenlabs_quota", "elevenlabs_key", "speech_quota", "speech_key"].contains(error.code) { refused = (.now + 600, error) }
            if error.code == "speech_unreachable" { refused = (.now + 60, error) }
            throw error
        }
    }

    private static func maker(_ provider: String) -> String { VoiceProvider.inSentence(provider).capitalizedFirst }

    @discardableResult
    func loadInfo(_ store: AcornStore) async -> VoiceInfo? {
        use(store)
        if let i = try? await store.api.voiceInfo(), server == store.account.id { set(i) }
        return info
    }

    func status(_ store: AcornStore) -> VoiceStatus.State? { server == store.account.id ? info?.status.state : nil }

    func set(_ i: VoiceInfo) {
        if info?.status != i.status || info?.settings.speaks != i.settings.speaks || info?.providers != i.providers { refused = nil }
        info = i
        infoAt = .now
    }

    func isSampling(_ id: String) -> Bool { reader.item == Self.samplePrefix + id }

    var sampleProblem: SpeechProblem? { sampled ? reader.problem : nil }
    private var sampled = false

    func stopSample() {
        if reader.item?.hasPrefix(Self.samplePrefix) == true { reader.stop() }
        if sampled { reader.dismissProblem() }
    }

    func sampleTerm(_ t: VoiceTermInput) {
        sample("term", t.term, voice: SpeechVoice(system: systemVoice.isEmpty ? SystemVoice.best(for: "", wanted: nil)?.id : systemVoice,
                                                 terms: [SpokenTerm(term: t.term, say: t.say, heard: [])]))
    }

    #if os(iOS)
    func offerMicrophones() {
        guard !dictation.isActive, !reader.isActive else { return }
        SystemAudioHardware.offerMicrophones()
        devices.refresh()
    }
    #endif

    func sample(_ id: String, _ text: String, voice: SpeechVoice) {
        if isSampling(id) { reader.stop(); return }
        cancelDictation()
        var v = voice
        v.isExact = v.server != nil || v.system != nil
        sampled = true
        reader.read(text, item: Self.samplePrefix + id, title: "", voice: v)
    }

    func play(_ sound: Data) {
        stopSample()
        let maker = Self.maker(speaker)
        sample("test", "Test", voice: SpeechVoice(server: { _ in .init(data: sound, name: nil, maker: maker) }))
    }

    func sample(_ voice: VoiceOption, of provider: String, store: AcornStore) {
        let api = store.api, maker = Self.maker(provider)
        let words = Self.greeting(voice.name, sampleLanguage) ?? Self.greeting(voice.name, "en") ?? voice.name
        sample("eleven." + voice.id, "Hello.", voice: SpeechVoice(server: { _ in
            if let url = voice.previewUrl.flatMap(URL.init(string:)) {
                let (data, response) = try await URLSession.shared.data(from: url)
                guard (response as? HTTPURLResponse)?.statusCode == 200 else { throw AcornError(code: "sample", message: String(localized: "The sample could not be loaded.")) }
                return .init(data: data, name: voice.name, maker: maker)
            }
            return .init(data: try await api.speech(text: words, voiceId: voice.id, provider: provider == VoiceProvider.elevenLabs ? nil : provider), name: voice.name, maker: maker)
        }))
    }

    private var sampleLanguage: String {
        if let chosen = info?.settings.language, !chosen.isEmpty { return chosen }
        return Locale.app.language.languageCode?.identifier ?? "en"
    }

    func sample(_ voice: SystemVoice, says name: String? = nil) {
        sample("system." + voice.id, Self.greeting(name ?? voice.name, voice.language) ?? name ?? voice.name, voice: SpeechVoice(system: voice.id, terms: spokenTerms))
    }

    static func greeting(_ name: String, _ language: String) -> String? {
        switch language.prefix(2) {
        case "de": "Hallo, ich bin \(name). So klinge ich."
        case "fr": "Bonjour, je suis \(name). Voici ma voix."
        case "es": "Hola, soy \(name). Así sueno yo."
        case "it": "Ciao, sono \(name). Questa è la mia voce."
        case "nl": "Hallo, ik ben \(name). Zo klink ik."
        case "pt": "Olá, eu sou \(name). Esta é a minha voz."
        case "en": "Hi, I'm \(name). This is how I sound."
        default: nil
        }
    }
}

extension AcornError {
    init(_ p: SpeechProblem) {
        var hint = p.recoverySuggestion ?? ""
        if let url = p.settingsURL { hint += " " + String(localized: "[Open Settings](\(url.absoluteString))") }
        self.init(code: "speech", message: p.errorDescription ?? String(localized: "Speech does not work."), hint: hint)
    }
}
