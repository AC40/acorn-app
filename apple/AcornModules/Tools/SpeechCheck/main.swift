// Real runs of dictation and reading aloud without a microphone or a sound:
//
//   swift run SpeechCheck hear <recording> [language] [term,term…]
//   swift run SpeechCheck voices
//   swift run SpeechCheck speak <text>
//   swift run SpeechCheck devices
//   swift run SpeechCheck assets      (which languages are on this Mac)
//
// "hear" plays the recording into dictation (make one with
// `say -o file.wav --data-format=LEI16@22050 "…"`), "speak" makes the sound of
// the device's voice as a file and plays it silently.
import AcornSpeech
import Foundation
import Speech

setvbuf(stdout, nil, _IOLBF, 0)
let args = Array(CommandLine.arguments.dropFirst())
func out(_ s: String) { print(s) }

/// Is the language of each model on this device?
func assets(_ language: String) async -> String {
    let locale = Locale(identifier: language)
    var out = ["speech model \(SpeechTranscriber.isAvailable ? "works here" : "does not work here")"]
    if let l = await SpeechTranscriber.supportedLocale(equivalentTo: locale) {
        out.append("speech \(await AssetInventory.status(forModules: [SpeechTranscriber(locale: l, preset: .progressiveTranscription)]))")
    }
    if let l = await DictationTranscriber.supportedLocale(equivalentTo: locale) {
        out.append("dictation \(await AssetInventory.status(forModules: [DictationTranscriber(locale: l, preset: .progressiveLongDictation)]))")
    }
    return out.joined(separator: ", ")
}

switch args.first {
case "hear" where args.count > 1:
    let config = FileManager.default.temporaryDirectory.appending(path: "speechcheck-\(UUID().uuidString).json")
    try JSONSerialization.data(withJSONObject: ["recording": args[1], "permission": "granted"]).write(to: config)
    setenv("ACORN_SPEECH_STANDIN", config.path, 1)
    defer { try? FileManager.default.removeItem(at: config) }
    let d = Dictation()
    let t0 = Date()
    func at() -> String { String(format: "%5.2f", Date().timeIntervalSince(t0)) }
    d.onText = { out("\(at())  \($0)") }
    let terms = args.count > 3 ? args[3].split(separator: ",").map { SpokenTerm(term: String($0)) } : []
    await d.start(language: args.count > 2 && args[2] != "-" ? args[2] : nil, terms: terms)
    out("\(at())  -- \(d.phase)")
    let long = (try? FileManager.default.attributesOfItem(atPath: args[1])[.size] as? Int).flatMap { Double($0) / 44100 } ?? 5
    try await Task.sleep(for: .seconds(min(60, long + 1)))
    await d.stop()
    out("\(at())  -- ended: \(d.problem.map { "\($0)" } ?? "ok")")
    out("TEXT: \(d.text)")
    exit(d.problem == nil ? 0 : 1)
case "voices":
    for v in SystemVoice.all() { out("\(v.id)\t\(v.name)\t\(v.languageName)\t\(v.quality)") }
case "assets":
    for l in ["en-US", "de-DE"] { out("\(l): \(await assets(l))") }
case "devices":
    let a = AudioDevices()
    for d in AudioDirection.allCases { out("\(d): \(a.devices(d).map(\.name)) automatic: \(a.system(d)?.name ?? "-")") }
case "speak" where args.count > 1:
    if ProcessInfo.processInfo.environment["ACORN_SPEECH_STANDIN"] == nil {
        out("Set ACORN_SPEECH_STANDIN=none, else this makes a sound.")
        exit(2)
    }
    let r = SpeechReader(defaults: UserDefaults(suiteName: "speechcheck")!)
    r.speed = 2
    r.read(args[1], item: "x", title: "Check", voice: SpeechVoice())
    var last = SpeechReader.Phase.idle
    while r.isActive {
        if r.phase != last { last = r.phase; out("\(last) \(r.voiceName) \(Int(r.progress * 100)) %") }
        try await Task.sleep(for: .milliseconds(20))
    }
    out("ended: \(r.problem.map { "\($0)" } ?? "ok")")
default:
    out("hear <recording> [language] [terms] | voices | devices | speak <text>")
}
