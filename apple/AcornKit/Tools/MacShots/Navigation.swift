import AcornKit
import AcornUI
import AppKit

@MainActor extension Command {
    private enum Page: String, CaseIterable {
        case inbox, routines, tasks, files, pages, skills, usage, meetings
        var item: SidebarItem {
            switch self {
            case .inbox: .inbox
            case .routines: .library(.routines)
            case .tasks: .library(.tasks)
            case .files: .library(.files)
            case .pages: .library(.pages)
            case .skills: .library(.skills)
            case .usage: .library(.usage)
            case .meetings: .library(.meetings)
            }
        }
    }

    static func bot(_ name: String) throws -> Bot {
        guard let bot = Shots.store.bots.first(where: { $0.name == name || $0.handle == name }) else { throw Problem("no bot \(name)") }
        return bot
    }

    static func group(_ name: String) throws -> BotGroup {
        guard let group = Shots.store.groups.first(where: { $0.name == name }) else { throw Problem("no group \(name)") }
        return group
    }

    private static func opens(_ name: String, options: [String] = [], _ help: String, close: @escaping Step, open: @escaping @MainActor (String, Fields) throws -> Step) -> Command {
        Command(name, options: options, help + "; \"\" closes it") { f in
            let title = try f.text()
            return try title.isEmpty ? close : open(title, f)
        }
    }

    static var navigation: [Command] {
        [
            Command("select", "\"inbox\", \"routines\", \"tasks\", \"files\", \"pages\", \"skills\", \"usage\", \"meetings\", \"bot:<name>\" or \"group:<name>\"") { f in
                let s = try f.text()
                if s.hasPrefix("group:") { return { Shots.app.selection = .group(try group(String(s.dropFirst(6))).id) } }
                if s.hasPrefix("bot:") { return { Shots.app.selection = .bot(try bot(String(s.dropFirst(4))).id) } }
                let page: Page = try f.one()
                return { Shots.app.selection = page.item }
            },
            Command("page", "open the page with that title (the newest)") { f in
                let title = try f.text()
                return {
                    await Shots.store.refreshPages()
                    guard let p = Shots.store.pages.first(where: { $0.title == title || $0.name == title }) else { throw Problem("no page \(title)") }
                    Shots.app.open(page: p.id)
                }
            },
            Command("pageWindow", "open the page with that title in its own window (window \"page\")") { f in
                let title = try f.text()
                return {
                    await Shots.store.refreshPages()
                    guard let p = Shots.store.pages.first(where: { $0.title == title }) else { throw Problem("no page \(title)") }
                    Shots.page?.close()
                    Shots.page = Shots.makeWindow(PageWindowContent(pageId: p.id).environment(Shots.app).frame(minWidth: 480, minHeight: 360), size: CGSize(width: 820, height: 700))
                }
            },
            Command("meeting", options: ["atMs"], "open the meeting with that title, at that moment") { f in
                let title = try f.text(), at = try f.whole("atMs")
                return {
                    let all = Shots.store.meetings
                    await all.load()
                    guard let m = all.meetings.first(where: { $0.title == title }) else { throw Problem("no meeting \(title), only \(all.meetings.map(\.title))") }
                    Shots.app.open(meeting: m.id, atMs: at)
                }
            },
            opens("task", "open the newest background task with that title", close: { Shots.app.panel = nil }) { title, _ in
                {
                    guard let t = Shots.store.tasks.first(where: { $0.title == title }) else { throw Problem("no task \(title), only \(Shots.store.tasks.map(\.title))") }
                    Shots.app.open(task: t)
                }
            },
            opens("routine", "open a routine", close: { Shots.app.routineSheet = nil }) { name, _ in
                {
                    guard let r = Shots.store.routines.first(where: { $0.name == name }) else { throw Problem("no routine \(name)") }
                    Shots.app.routineSheet = .detail(r.id)
                }
            },
            opens("botSettings", options: ["page"], "open Configure Bot for that bot, on that page", close: { Shots.app.botSettings = nil }) { name, f in
                let section: BotSettingsSection = try f.one("page") ?? .profile
                return { Shots.app.botSettings = .init(botId: try bot(name).id, section: section) }
            },
            opens("editGroup", "open Edit Group for that group", close: { Shots.app.editGroup = nil }) { name, _ in
                { Shots.app.editGroup = .init(groupId: try group(name).id) }
            },
            Command("jump", "search the messages of the selected chat and open the newest hit") { f in
                let words = try f.text()
                return {
                    var botId: String?, groupId: String?
                    if case .bot(let id) = Shots.app.selection { botId = id }
                    if case .group(let id) = Shots.app.selection { groupId = id }
                    guard let hit = try await Shots.store.api.search(words, botId: botId, groupId: groupId, limit: 1, newest: true).hits.first else { throw Problem("no hit for \(words)") }
                    Shots.app.open(hit: hit, query: words)
                }
            },
            Command("action", "run an app action (the raw value of an AppAction), as its shortcut would") { f in
                let action: AppAction = try f.one()
                return { if !Shots.app.perform(action) { throw Problem("\(action.rawValue) cannot run now") } }
            },
            toggle("inspector", "show or hide the bot's side panel") { Shots.app.showsInspector = $0 },
            toggle("palette", "show or hide the command palette") { Shots.app.showsCommandPalette = $0 },
            toggle("newBot", "show or hide the New Bot sheet") { Shots.app.showsNewBot = $0 },
            toggle("newGroup", "show or hide the New Group sheet") { Shots.app.showsNewGroup = $0 },
            toggle("shortcuts", "show or hide the page of the shortcuts") { Shots.app.showsShortcuts = $0 },
            toggle("feedback", "show or hide the Send Feedback sheet") { Shots.app.showsFeedback = $0 },
            plain("closeSheets", "close what asks a question or a name") {
                let app = Shots.app!
                (app.snoozing, app.duplicatingBot, app.namingSection, app.confirmingDelete, app.renamingChat) = (nil, nil, nil, nil, nil)
                app.meetingSheet = nil
            },
            plain("selection", "print the selection of the sidebar") { print("selection", String(describing: Shots.app.selection)) },
        ]
    }
}
