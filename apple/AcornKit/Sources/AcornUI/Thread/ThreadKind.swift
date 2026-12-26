import SwiftUI

/// Whose thread it is. Only a bot's own chat takes all commands; the others
/// say here what differs.
enum ThreadKind: Equatable {
    case chat
    case group(BotGroup)
    case task(BotTask)
    /// A side question.
    case side(SideChat)

    var group: BotGroup? { if case .group(let group) = self { group } else { nil } }
    var task: BotTask? { if case .task(let task) = self { task } else { nil } }
    var side: SideChat? { if case .side(let side) = self { side } else { nil } }
    /// A bot's own chat: brain, voice, a queue that can be changed.
    var isChat: Bool { self == .chat }

    /// Reactions and replies. A task's thread is work to look at, and a side question is kept apart.
    var takesReplies: Bool {
        switch self {
        case .chat, .group: true
        case .task, .side: false
        }
    }

    /// The commands that make sense here; nil for all of them.
    var commands: Set<AcornCommand>? {
        switch self {
        case .chat: nil
        case .group: [.stop, .files, .attach, .dictate, .new, .help]
        case .task, .side: [.stop, .files, .attach, .dictate]
        }
    }

    /// The end of "… works in a bot's own chat, not".
    var place: String {
        switch self {
        case .chat: "here"
        case .group: String(localized: "in a group")
        case .task: String(localized: "in a task")
        case .side: String(localized: "on the side")
        }
    }

    /// The bot whose files a path in the thread means. `bot` is who wrote it,
    /// or the stand-in for the thread, whose id the files API does not know.
    func filesOwner(_ bot: Bot) -> String {
        switch self {
        case .chat: bot.id
        case .group(let group): bot.id == group.id ? group.memberIds.first ?? bot.id : bot.id
        case .task(let task): task.workerId.isEmpty ? task.botId : task.workerId
        case .side(let side): side.botId
        }
    }

    /// Without what changes while the bot works: a row must not be drawn again for it.
    var forRows: ThreadKind {
        switch self {
        case .chat, .group: self
        case .task(let task): .task(task.forRows)
        case .side(let side): .side(side.forRows)
        }
    }
}

extension EnvironmentValues {
    /// The kind of the thread that is shown.
    @Entry var threadKind = ThreadKind.chat
}
