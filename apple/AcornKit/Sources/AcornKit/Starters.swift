import Foundation

/// First messages that fit a bot's role, found by its words. No model is asked.
public enum Starters {
    private static let known: [(words: [String], prompts: [String])] = [
        (["code", "coding", "developer", "engineer", "software", "programm", "devops", "deploy", "github", "entwickl"],
         [String(localized: "Look at my project and tell me what it does"), String(localized: "Find a bug that is easy to fix, and fix it"), String(localized: "Write tests for the part that has none")]),
        (["travel", "trip", "flight", "hotel", "reise", "holiday", "vacation"],
         [String(localized: "Plan a weekend trip for two, about €500"), String(localized: "What should I pack for four days in the mountains?"), String(localized: "Compare train and plane for my next trip")]),
        (["cook", "recipe", "food", "meal", "kitchen", "kochen", "rezept", "nutrition"],
         [String(localized: "Plan five simple dinners and a shopping list"), String(localized: "What can I cook in 20 minutes with eggs and spinach?"), String(localized: "Remember what I do not eat:") + " "]),
        (["fitness", "train", "sport", "health", "workout", "running", "gesundheit", "coach"],
         [String(localized: "Make a plan for three short workouts a week"), String(localized: "Ask me what you need to know to set a goal"), String(localized: "Remind me to move every weekday at 15:00")]),
        (["money", "finance", "budget", "tax", "invoice", "account", "invest", "finanz", "steuer", "rechnung"],
         [String(localized: "Make a simple monthly budget with me"), String(localized: "Read the invoices in my folder and add them up"), String(localized: "Which subscriptions should I check?")]),
        (["mail", "inbox", "newsletter", "e-mail"],
         [String(localized: "Which mails need an answer from me today?"), String(localized: "Draft a friendly reply that says no"), String(localized: "Every morning at 8, sum up what came in")]),
        (["calendar", "schedule", "assistant", "secretary", "organi", "assistent", "reminder", "chief of staff"],
         [String(localized: "What does my day look like?"), String(localized: "Every weekday at 8, send me a short plan for the day"), String(localized: "Ask me about my open tasks and sort them")]),
        (["research", "analyst", "news", "market", "analys", "recherche", "science", "study", "investigat"],
         [String(localized: "Give me the state of a topic in ten lines, with sources:") + " ", String(localized: "Compare three products for me:") + " ", String(localized: "Every Monday, tell me what is new in my field")]),
        (["write", "writer", "editor", "copy", "blog", "text", "content", "schreib", "redakt", "translat", "story", "marketing", "social media"],
         [String(localized: "Make this text shorter and clearer:") + " ", String(localized: "Give me five headlines for:") + " ", String(localized: "Learn my style from these examples:") + " "]),
        (["teach", "tutor", "learn", "language", "lehrer", "math", "school", "homework", "lern"],
         [String(localized: "Explain a topic to me step by step:") + " ", String(localized: "Quiz me with five questions, one at a time"), String(localized: "Make a two-week learning plan for:") + " "]),
        (["design", "ui", "ux", "brand", "logo", "image", "photo", "bild"],
         [String(localized: "Give me honest feedback on this design"), String(localized: "Suggest three colour directions for:") + " ", String(localized: "Make a page that shows the idea")]),
        (["data", "excel", "spreadsheet", "statistic", "sql", "daten", "report", "chart"],
         [String(localized: "Read this file and tell me what stands out"), String(localized: "Make a chart of these numbers:") + " ", String(localized: "Turn this list into a clean table:") + " "]),
        (["home", "house", "garden", "smart home", "haus", "garten", "family", "familie"],
         [String(localized: "Make a cleaning plan that takes 15 minutes a day"), String(localized: "What needs doing in the garden this month?"), String(localized: "Keep a shopping list for us")]),
        (["support", "customer", "sales", "crm", "kunden", "vertrieb"],
         [String(localized: "Draft an answer to this customer:") + " ", String(localized: "Collect the questions customers ask most"), String(localized: "Write a short follow-up for:") + " "]),
    ]

    private static let general = [String(localized: "What can you do for me?"), String(localized: "Ask me three questions to get to know my work"), String(localized: "Every weekday at 8, send me a short overview of my day")]

    public static func prompts(name: String, role: String) -> [String] {
        let words = role.lowercased().split(whereSeparator: { !$0.isLetter && $0 != "-" }).map(String.init)
        let whole = " " + words.joined(separator: " ") + " "
        func score(_ keys: [String]) -> Int {
            keys.reduce(0) { n, key in
                // Short keys are whole words ("ui" is not in "build"); long ones may start one.
                n + (key.contains(" ") ? (whole.contains(" \(key) ") ? 2 : 0) : words.contains { key.count < 4 ? $0 == key : $0.hasPrefix(key) } ? 1 : 0)
            }
        }
        let ranked = known.enumerated().map { (score($1.words), -$0, $1.prompts) }.filter { $0.0 > 0 }.sorted { ($0.0, $0.1) > ($1.0, $1.1) }
        guard let best = ranked.first else { return general }
        // The best field, and one of the second when the role names two.
        return ranked.count > 1 ? [best.2[0], best.2[1], ranked[1].2[0]] : best.2
    }
}
