import Foundation

/// "/routine jeden Morgen um 9 …": the words for times in the language of the
/// app, put into the English ones that `ScheduleDraft.guess` knows. A language
/// without a list here loses only this guess; the time is then picked by hand.
enum ScheduleWords {
    static func inEnglish(_ text: String, language: String = Locale.app.language.languageCode?.identifier ?? "en") -> String {
        guard let words = lists[language] else { return text }
        return words.reduce(text.lowercased()) { $0.replacingOccurrences(of: "\\b(?:\($1.0))\\b", with: $1.1, options: .regularExpression) }
    }

    private static let lists: [String: [(String, String)]] = [
        "de": [
            ("(?:um |gegen )?(\\d{1,2}(?::\\d{2})?) uhr", "at $1"), ("um (\\d{1,2})", "at $1"),
            ("(?:jeden|an jedem) werktag|werktags|an werktagen", "every weekday"),
            ("jeden tag|täglich", "every day"), ("jede stunde|stündlich", "every hour"),
            ("jeden morgen|morgens", "every morning"), ("jeden mittag|mittags", "every noon"),
            ("jeden nachmittag|nachmittags", "every afternoon"), ("jeden abend|abends", "every evening"), ("jede nacht|nachts", "every night"),
            ("alle (\\d+) stunden", "every $1 hours"), ("alle (\\d+) minuten", "every $1 minutes"),
            ("montags?", "monday"), ("dienstags?", "tuesday"), ("mittwochs?", "wednesday"), ("donnerstags?", "thursday"),
            ("freitags?", "friday"), ("samstags?|sonnabends?", "saturday"), ("sonntags?", "sunday"),
            ("jeden|jede|jedes", "every"),
        ],
    ]
}
