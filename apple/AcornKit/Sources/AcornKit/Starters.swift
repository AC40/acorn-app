import Foundation

/// First messages that fit a bot's role, found by its words. No model is asked.
public enum Starters {
    private static let known: [(words: [String], prompts: [String])] = [
        (["code", "coding", "developer", "engineer", "software", "programm", "devops", "deploy", "github", "entwickl"],
         ["Look at my project and tell me what it does", "Find a bug that is easy to fix, and fix it", "Write tests for the part that has none"]),
        (["travel", "trip", "flight", "hotel", "reise", "holiday", "vacation"],
         ["Plan a weekend trip for two, about €500", "What should I pack for four days in the mountains?", "Compare train and plane for my next trip"]),
        (["cook", "recipe", "food", "meal", "kitchen", "kochen", "rezept", "nutrition"],
         ["Plan five simple dinners and a shopping list", "What can I cook in 20 minutes with eggs and spinach?", "Remember what I do not eat: "]),
        (["fitness", "train", "sport", "health", "workout", "running", "gesundheit", "coach"],
         ["Make a plan for three short workouts a week", "Ask me what you need to know to set a goal", "Remind me to move every weekday at 15:00"]),
        (["money", "finance", "budget", "tax", "invoice", "account", "invest", "finanz", "steuer", "rechnung"],
         ["Make a simple monthly budget with me", "Read the invoices in my folder and add them up", "Which subscriptions should I check?"]),
        (["mail", "inbox", "newsletter", "e-mail"],
         ["Which mails need an answer from me today?", "Draft a friendly reply that says no", "Every morning at 8, sum up what came in"]),
        (["calendar", "schedule", "assistant", "secretary", "organi", "assistent", "reminder", "chief of staff"],
         ["What does my day look like?", "Every weekday at 8, send me a short plan for the day", "Ask me about my open tasks and sort them"]),
        (["research", "analyst", "news", "market", "analys", "recherche", "science", "study", "investigat"],
         ["Give me the state of a topic in ten lines, with sources: ", "Compare three products for me: ", "Every Monday, tell me what is new in my field"]),
        (["write", "writer", "editor", "copy", "blog", "text", "content", "schreib", "redakt", "translat", "story", "marketing", "social media"],
         ["Make this text shorter and clearer: ", "Give me five headlines for: ", "Learn my style from these examples: "]),
        (["teach", "tutor", "learn", "language", "lehrer", "math", "school", "homework", "lern"],
         ["Explain a topic to me step by step: ", "Quiz me with five questions, one at a time", "Make a two-week learning plan for: "]),
        (["design", "ui", "ux", "brand", "logo", "image", "photo", "bild"],
         ["Give me honest feedback on this design", "Suggest three colour directions for: ", "Make a page that shows the idea"]),
        (["data", "excel", "spreadsheet", "statistic", "sql", "daten", "report", "chart"],
         ["Read this file and tell me what stands out", "Make a chart of these numbers: ", "Turn this list into a clean table: "]),
        (["home", "house", "garden", "smart home", "haus", "garten", "family", "familie"],
         ["Make a cleaning plan that takes 15 minutes a day", "What needs doing in the garden this month?", "Keep a shopping list for us"]),
        (["support", "customer", "sales", "crm", "kunden", "vertrieb"],
         ["Draft an answer to this customer: ", "Collect the questions customers ask most", "Write a short follow-up for: "]),
    ]

    private static let general = ["What can you do for me?", "Ask me three questions to get to know my work", "Every weekday at 8, send me a short overview of my day"]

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
