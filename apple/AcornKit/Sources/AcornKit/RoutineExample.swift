import Foundation

/// A ready-made routine to start from. It only fills in the editor; the user
/// picks the bot, changes what they like and adds it.
public struct RoutineExample: Identifiable, Hashable, Sendable {
    public var id: String
    public var name: String
    /// What it does, in one line.
    public var line: String
    public var symbol: String
    public var prompt: String
    public var schedule: ScheduleDraft
    public var notify: RoutineNotify

    public func input(botId: String) -> RoutineInput {
        RoutineInput(botId: botId, name: name, prompt: prompt, schedule: schedule.schedule(), notify: notify)
    }

    public static let all: [RoutineExample] = [
        RoutineExample(id: "briefing", name: "Morning briefing", line: "Your calendar, mail and what matters today.", symbol: "sun.max",
                       prompt: "Look at my calendar for today and at new mail since yesterday evening. Tell me in at most six lines what matters today: meetings I must prepare for, mail that needs an answer, and anything that changed. Skip newsletters.",
                       schedule: .weekly(days: [1, 2, 3, 4, 5], hour: 8, minute: 0), notify: .always),
        RoutineExample(id: "inbox", name: "Inbox check", line: "Only mail that needs you.", symbol: "tray.full",
                       prompt: "Check my inbox for new mail that needs an answer or a decision from me. Name the sender, say in one line what they want, and suggest an answer. Do not send anything.",
                       schedule: .everyHours(3), notify: .onFindings),
        RoutineExample(id: "news", name: "News on a topic", line: "What is new on something you follow.", symbol: "newspaper",
                       prompt: "Search the web for news from the last day about [your topic]. Give me at most five points, each with one sentence and its link. Leave out rumours and what is not new.",
                       schedule: .dailyAt(hour: 18, minute: 0), notify: .onFindings),
        RoutineExample(id: "price", name: "Price watch", line: "Tells you when something gets cheaper.", symbol: "tag",
                       prompt: "Look up the price of [the product and its link]. Compare it with the price in your last report. Tell me only when it is lower than before or below [your limit].",
                       schedule: .everyHours(6), notify: .onFindings),
        RoutineExample(id: "website", name: "Website check", line: "Is my site up, and does it look right?", symbol: "globe",
                       prompt: "Open [your website]. Check that it loads, that the main pages work, and that no text or picture is missing. Tell me only when something is wrong, with the address and what you saw.",
                       schedule: .everyHours(4), notify: .onFindings),
        RoutineExample(id: "server", name: "Server health", line: "Disk, memory and failed services.", symbol: "server.rack",
                       prompt: "Check the free disk space, the memory and the failed services of this server. Tell me only when a disk is over 85 percent full, memory is short or a service failed. Do not change anything.",
                       schedule: .everyHours(6), notify: .onFindings),
        RoutineExample(id: "tidy", name: "Tidy up files", line: "Sorts what piled up in a folder.", symbol: "folder.badge.gearshape",
                       prompt: "Look at the folder [folder] and sort new files into folders by what they are. Do not delete anything and do not rename files. Tell me what you moved and what you were not sure about.",
                       schedule: .weekly(days: [5], hour: 17, minute: 0), notify: .always),
        RoutineExample(id: "review", name: "Weekly review", line: "What got done, and what is still open.", symbol: "checklist",
                       prompt: "Look at what we worked on this week in this chat, my calendar and my notes. Write a short review: what is done, what is still open, and the three most important things for next week.",
                       schedule: .weekly(days: [5], hour: 16, minute: 0), notify: .always),
        RoutineExample(id: "birthdays", name: "Birthdays", line: "A reminder a week before, with ideas.", symbol: "gift",
                       prompt: "Check my contacts and calendar for birthdays in the next seven days. Name the person and the day, and suggest one small gift or a message.",
                       schedule: .weekly(days: [1], hour: 9, minute: 0), notify: .onFindings),
        RoutineExample(id: "learn", name: "Learn one thing", line: "A short lesson every day.", symbol: "graduationcap",
                       prompt: "Teach me one new thing about [your subject] in at most 150 words, with one example. Build on your earlier lessons. End with one question that I can answer here.",
                       schedule: .dailyAt(hour: 12, minute: 0), notify: .always),
    ]
}
