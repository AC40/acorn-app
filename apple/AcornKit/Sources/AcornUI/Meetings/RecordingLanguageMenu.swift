import AcornKit
import SwiftUI

struct RecordingLanguageMenu: View {
    var desk: RecordingDesk

    var body: some View {
        if let live = desk.recorder?.language {
            let chosen = desk.current?.language ?? "", own = Self.own, title = String(localized: "Spoken language")
            ChoiceMenu(title, value: Self.words(chosen: chosen, live)) {
                Picker(title, selection: Binding(get: { chosen }, set: { desk.setLanguage($0) })) {
                    ForEach(own, id: \.code) { Text($0.name).tag($0.code) }
                    Divider()
                    ForEach(VoiceSettingsRows.languages.filter { l in !own.contains { $0.code == l.code } }, id: \.code) { Text($0.name).tag($0.code) }
                }
                .pickerStyle(.inline).labelsHidden()
            }
            .help("Language of the live transcript, for this recording only")
            .accessibilityIdentifier("recording.language")
        }
    }

    private static var own: [VoiceSettingsRows.Language] {
        let codes = [""] + Locale.preferredLanguages.compactMap { Locale(identifier: $0).language.languageCode?.identifier }
        return VoiceSettingsRows.languages.filter { codes.contains($0.code) }
    }

    static func words(chosen: String, _ live: RecordingLanguage) -> String {
        switch live {
        case .detecting: String(localized: "Detecting…")
        case .downloading(let code): String(localized: "Downloading \(name(code))…")
        case .hearing(let code): chosen.isEmpty ? String(localized: "Detected: \(name(code))") : name(code)
        case .failed: name(chosen)
        }
    }

    private static func name(_ code: String) -> String {
        VoiceSettingsRows.languages.first { $0.code == (code == "nb" ? "no" : code) }?.name ?? code.uppercased()
    }
}
