import SwiftUI

enum ThreadKind: Equatable {
    case chat
    case group(BotGroup)
    case task(BotTask)
    case side(SideChat)

    var group: BotGroup? { if case .group(let group) = self { group } else { nil } }
    var task: BotTask? { if case .task(let task) = self { task } else { nil } }
    var side: SideChat? { if case .side(let side) = self { side } else { nil } }
    var isChat: Bool { self == .chat }

    var takesReplies: Bool {
        switch self {
        case .chat, .group: true
        case .task, .side: false
        }
    }

    var commands: Set<AcornCommand>? {
        switch self {
        case .chat: nil
        case .group: [.stop, .files, .attach, .dictate, .new, .help]
        case .task, .side: [.stop, .files, .attach, .dictate]
        }
    }

    var place: String {
        switch self {
        case .chat: "here"
        case .group: String(localized: "in a group")
        case .task: String(localized: "in a task")
        case .side: String(localized: "on the side")
        }
    }

    func filesOwner(_ bot: Bot) -> String {
        switch self {
        case .chat: bot.id
        case .group(let group): bot.id == group.id ? group.memberIds.first ?? bot.id : bot.id
        case .task(let task): task.workerId.isEmpty ? task.botId : task.workerId
        case .side(let side): side.botId
        }
    }

    var forRows: ThreadKind {
        switch self {
        case .chat, .group: self
        case .task(let task): .task(task.forRows)
        case .side(let side): .side(side.forRows)
        }
    }
}

extension EnvironmentValues {
    @Entry var threadKind = ThreadKind.chat
}
