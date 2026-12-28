import Foundation

extension Locale {
    public static let app = Locale(identifier: Bundle.main.preferredLocalizations.first ?? "en")

    public static var appIsEnglish: Bool { app.language.languageCode == .english }

    public static var appNumbers: Locale { appIsEnglish ? Locale(identifier: "en_US") : .current }
}

extension Sequence where Element == String {
    public var allOf: String { Array(self).formatted(.list(type: .and).locale(.app)) }
    public var anyOf: String { Array(self).formatted(.list(type: .or).locale(.app)) }
}

extension String {
    public var insideSentence: String { Locale.appIsEnglish ? lowercased() : self }

    public var afterOtherWords: String {
        guard Locale.appIsEnglish, let first, dropFirst().first?.isUppercase != true else { return self }
        return first.lowercased() + dropFirst()
    }
}

extension LocalizedStringResource {
    /// The text in the language of the app. Not `String(localized: self)`: for a
    /// resource the system reads the whole file of texts again each time (about
    /// 4 ms, and the menu bar has 70 names). The bundle keeps what it has read.
    public var text: String {
        let none = "\u{0}"
        let found = Bundle.main.localizedString(forKey: key, value: none, table: table)
        return found == none || found.contains("%") ? String(localized: self) : found
    }

    public var searchWords: String {
        Locale.appIsEnglish ? key : "\(text) \(key)"
    }
}
