import Foundation

// The apps speak the languages of Apps/Texts/Localizable.xcstrings. A text is
// made with String(localized:), which looks in the bundle of the app and gives
// the English text where there is none: docs/TRANSLATING.md.

extension Locale {
    /// The language that the app speaks, for lists and names of languages. The
    /// device may have a language that the app does not speak.
    public static let app = Locale(identifier: Bundle.main.preferredLocalizations.first ?? "en")

    public static var appIsEnglish: Bool { app.language.languageCode == .english }

    /// For money and large numbers: "$8.50" in an English sentence on every
    /// device, "8,50 $" in the other languages.
    public static var appNumbers: Locale { appIsEnglish ? Locale(identifier: "en_US") : .current }
}

extension Sequence where Element == String {
    /// "Ana, Ben, and Cy" in the language of the app.
    public var allOf: String { Array(self).formatted(.list(type: .and).locale(.app)) }
    /// "Ana, Ben, or Cy"
    public var anyOf: String { Array(self).formatted(.list(type: .or).locale(.app)) }
}

extension String {
    /// A title inside a sentence: "All files" → "all files". Only English does
    /// that to every word; a German noun keeps its capital.
    public var insideSentence: String { Locale.appIsEnglish ? lowercased() : self }

    /// The start of a sentence after other words. "GitHub issue" and "HTTP
    /// request" keep their capitals.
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
        // No text in the file (as in the tests), or one with values to fill in.
        return found == none || found.contains("%") ? String(localized: self) : found
    }

    /// For search: the words in the language of the app, and the English ones,
    /// which people know from the web. In English only once, or they would count double.
    public var searchWords: String {
        Locale.appIsEnglish ? key : "\(text) \(key)"
    }
}
