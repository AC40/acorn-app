import SwiftUI

extension Date {
    /// "now", "3m", "2h", "Yesterday", "12 Dec", "12 Dec 2023".
    var shortRelative: String {
        let s = -timeIntervalSinceNow
        if s < 45 { return String(localized: "now") }
        if s < 3600 { return DurationWords.minutes(max(1, Int(s / 60))) }
        if s < 86400 && Calendar.current.isDateInToday(self) { return DurationWords.hours(Int(s / 3600)) }
        if Calendar.current.isDateInYesterday(self) { return String(localized: "Yesterday") }
        if s < 6 * 86400 { return formatted(.dateTime.weekday(.abbreviated)) }
        let day = Date.FormatStyle.dateTime.day().month(.abbreviated)
        return formatted(s > 330 * 86400 ? day.year() : day)
    }

    /// "just now", "5 min ago", "2 h ago", "yesterday", then a date: in a sentence or alone.
    func ago(now: Date = .now) -> String {
        let s = now.timeIntervalSince(self)
        if s < 60 { return String(localized: "just now") }
        if s < 3600 { return String(localized: "\(Int(s / 60)) min ago") }
        if s < 86400 { return String(localized: "\(Int(s / 3600)) h ago") }
        let calendar = Calendar.current
        if let day = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(self, inSameDayAs: day) { return String(localized: "yesterday") }
        let day = Date.FormatStyle.dateTime.day().month(.abbreviated)
        return formatted(calendar.isDate(self, equalTo: now, toGranularity: .year) ? day : day.year())
    }

    /// "Today", "Yesterday", "Thursday 17 December": the heading of a day.
    var dayName: String {
        if Calendar.current.isDateInToday(self) { return String(localized: "Today") }
        if Calendar.current.isDateInYesterday(self) { return String(localized: "Yesterday") }
        let day = Date.FormatStyle.dateTime.weekday(.wide).day().month(.wide)
        return formatted(Calendar.current.isDate(self, equalTo: .now, toGranularity: .year) ? day : day.year())
    }
}

/// A short relative time ("now", "3m", "2h") that stays correct while it is
/// on screen: it is drawn again at every full minute.
struct RelativeTime: View {
    let date: Date
    init(_ date: Date) { self.date = date }
    var body: some View {
        TimelineView(.everyMinute) { _ in Text(date.shortRelative) }
    }
}

extension Int {
    /// 1234 → "1.2k".
    var compact: String {
        if self < 1000 { return "\(self)" }
        if !Locale.appIsEnglish { return formatted(.number.notation(.compactName).precision(.significantDigits(1...3)).locale(.app)) }
        if self < 999_950 { return String(format: "%.1fk", Double(self) / 1000).replacingOccurrences(of: ".0k", with: "k") }
        // 999,950 and up would read "1000k", 999,950,000 and up "1000M".
        if self < 999_950_000 { return String(format: "%.1fM", Double(self) / 1_000_000).replacingOccurrences(of: ".0M", with: "M") }
        return String(format: "%.1fB", Double(self) / 1_000_000_000).replacingOccurrences(of: ".0B", with: "B")
    }

    /// "1 token", "1.2k tokens".
    var tokens: String { self == 1 ? String(localized: "1 token") : String(localized: "\(compact) tokens") }
}

/// Text in a list that may be very long: its first lines, and a button for the rest.
struct FoldingText: View {
    var text: AttributedString
    var lines = 8
    @State private var isOpen = false

    init(_ text: AttributedString, lines: Int = 8) {
        self.text = text
        self.lines = lines
    }
    init(_ text: String, lines: Int = 8) { self.init(AttributedString(text), lines: lines) }

    /// About 60 letters make a line; a little more is not worth a button.
    private var isLong: Bool { text.characters.count > (lines + 2) * 60 || text.characters.count { $0.isNewline } > lines + 2 }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(text).lineLimit(isLong && !isOpen ? lines : nil).fixedSize(horizontal: false, vertical: true)
            if isLong { Button(isOpen ? "Show Less" : "Show More") { Motion.toggle(opening: !isOpen) { isOpen.toggle() } }.buttonStyle(.acornLink) }
        }
    }
}
