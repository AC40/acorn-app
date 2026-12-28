@preconcurrency import AVFoundation
import Foundation
import NaturalLanguage
import Speech

struct HeardAs: Equatable, Sendable {
    var locale: Locale
    var text: String
    var confidence: Double

    var code: String { locale.language.languageCode?.identifier ?? locale.identifier }
}

struct LanguagePick: Equatable {
    static let clearLead = 0.25
    static let fewestLetters = 12

    var locale: Locale
    var isClear: Bool

    init?(_ heard: [HeardAs]) {
        guard let first = heard.first else { return nil }
        let codes = heard.map(\.code)
        let scores = heard.map { $0.confidence * Self.likeness($0.text, to: $0.code, among: codes) }
        let best = scores.indices.reduce(0) { scores[$1] > scores[$0] ? $1 : $0 }
        let second = scores.indices.filter { $0 != best }.map { scores[$0] }.max() ?? 0
        locale = scores[best] > 0 ? heard[best].locale : first.locale
        isClear = heard.count == 1 || scores[best] - second >= Self.clearLead && heard[best].text.filter(\.isLetter).count >= Self.fewestLetters
    }

    static func likeness(_ text: String, to code: String, among codes: [String]) -> Double {
        let r = NLLanguageRecognizer()
        r.languageConstraints = codes.map(language)
        r.processString(text)
        return r.languageHypotheses(withMaximum: codes.count)[language(code)] ?? 0
    }

    private static func language(_ code: String) -> NLLanguage { code == "zh" ? .simplifiedChinese : NLLanguage(rawValue: code) }
}

enum LanguageEar {
    static func hear(_ samples: [Float], as locale: Locale) async throws -> HeardAs {
        let module = SpeechTranscriber(locale: locale, transcriptionOptions: [], reportingOptions: [], attributeOptions: [.transcriptionConfidence])
        guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [module]),
              let from = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: Track.rate, channels: 1, interleaved: false),
              let converter = AVAudioConverter(from: from, to: format), let sound = PCM.buffer(samples, from),
              let input = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(Double(samples.count) * format.sampleRate / Track.rate) + 64) else {
            return HeardAs(locale: locale, text: "", confidence: 0)
        }
        converter.primeMethod = .none
        PCM.run(converter, sound, input)
        let analyzer = SpeechAnalyzer(modules: [module])
        let reading = Task {
            var text = "", sum = 0.0, letters = 0.0
            for try await r in module.results {
                text += String(r.text.characters)
                for run in r.text.runs {
                    guard let c = run.transcriptionConfidence else { continue }
                    let n = Double(r.text[run.range].characters.count)
                    sum += c * n
                    letters += n
                }
            }
            return HeardAs(locale: locale, text: text, confidence: letters > 0 ? sum / letters : 0)
        }
        do {
            _ = try await analyzer.analyzeSequence(Once(AnalyzerInput(buffer: input)))
            try await analyzer.finalizeAndFinishThroughEndOfInput()
        } catch {
            reading.cancel()
            await analyzer.cancelAndFinishNow()
            throw error
        }
        return try await reading.value
    }

    static func hear(_ samples: [Float], asAnyOf locales: [Locale]) async -> [HeardAs] {
        await withTaskGroup(of: (Int, HeardAs).self) { g in
            for (i, l) in locales.enumerated() {
                g.addTask { (i, (try? await hear(samples, as: l)) ?? HeardAs(locale: l, text: "", confidence: 0)) }
            }
            var all: [(Int, HeardAs)] = []
            for await x in g { all.append(x) }
            return all.sorted { $0.0 < $1.0 }.map(\.1)
        }
    }
}

enum SpeechModels {
    static func supported(_ wanted: [Locale]) async -> [Locale] {
        var out: [Locale] = []
        for w in wanted {
            guard let l = await SpeechTranscriber.supportedLocale(equivalentTo: w),
                  !out.contains(where: { $0.language.languageCode == l.language.languageCode }) else { continue }
            out.append(l)
        }
        return out
    }

    static func ofThisDevice() async -> [Locale] {
        let own = await supported(Locale.preferredLanguages.map(Locale.init(identifier:)) + [Locale.current])
        return own.isEmpty ? await supported([Locale(identifier: "en_US")]) : Array(own.prefix(3))
    }

    static func isInstalled(_ l: Locale) async -> Bool {
        let module = TrackRecognizer.module(l)
        if await AssetInventory.status(forModules: [module]) == .installed { return true }
        guard await SpeechTranscriber.installedLocales.contains(where: { $0.identifier(.bcp47) == l.identifier(.bcp47) }) else { return false }
        await makeRoom(for: l)
        _ = try? await AssetInventory.reserve(locale: l)
        return await AssetInventory.status(forModules: [module]) == .installed
    }

    static func install(_ l: Locale) async throws {
        await makeRoom(for: l)
        try await AssetInventory.assetInstallationRequest(supporting: [TrackRecognizer.module(l)])?.downloadAndInstall()
    }

    private static func makeRoom(for l: Locale) async {
        let reserved = await AssetInventory.reservedLocales
        guard reserved.count >= AssetInventory.maximumReservedLocales, !reserved.contains(l) else { return }
        let own = await ofThisDevice()
        if let old = reserved.first(where: { !own.contains($0) }) { _ = await AssetInventory.release(reservedLocale: old) }
    }
}
