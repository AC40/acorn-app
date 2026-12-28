import AcornFixtures
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Menus")
struct MenuTests {
    @Test func everyActionHasOnePlace() {
        let placed = AppMenu.allCases.flatMap(\.actions) + AppMenu.paletteOnly
        for action in AppAction.allCases {
            let n = placed.filter { $0 == action }.count
            #expect(n == 1, "\(action.rawValue) stands in \(n) menus. Give it one place in AppMenu.groups.")
        }
        #expect(Set(AppMenu.allCases.flatMap(\.shortcuts)) == Set(AppAction.allCases))
    }

    @Test func menusStayShort() {
        for menu in AppMenu.allCases {
            #expect(menu.actions.count <= 18, "\(menu.rawValue) has \(menu.actions.count) items")
            for group in menu.groups where group.first != .inbox {
                #expect(group.count <= 5, "a group of \(menu.rawValue) has \(group.count) items")
            }
        }
    }

    @Test func whatIsGreyIsWhatCannotRun() async {
        let app = await Stage.app()
        let store = app.store!
        func enabled(at place: SidebarItem) -> Set<AppAction> {
            app.selection = place
            return MenuState(app: app).enabled
        }
        #expect(enabled(at: .inbox).isDisjoint(with: [.brain, .find, .renameChat]))
        #expect(enabled(at: .bot(store.bots[0].id)).isSuperset(of: [.brain, .find, .renameChat]))
        #expect(enabled(at: .library(.files)).contains(.find) && !enabled(at: .library(.files)).contains(.brain))
    }

    @Test func namesFollowTheChat() async {
        let app = await Stage.app()
        app.selection = .bot(app.store!.bots[0].id)
        var facts = ChatFacts(app.currentChat!, in: app.store!)
        #expect(!facts.isGroup)
        #expect(AppAction.pinChat.title(for: facts) == (facts.isPinned ? "Unpin" : "Pin"))
        facts.isPinned = true; facts.isMuted = true; facts.isHidden = true; facts.isUnread = true
        #expect(AppAction.pinChat.title(for: facts) == "Unpin" && AppAction.pinChat.symbol(for: facts) == "pin.slash")
        #expect(AppAction.muteChat.title(for: facts) == "Unmute" && AppAction.muteChat.symbol(for: facts) == "bell")
        #expect(AppAction.hideChat.title(for: facts) == "Show in List" && AppAction.hideChat.symbol(for: facts) == "eye")
        #expect(AppAction.markUnread.title(for: facts) == "Mark as Read")
        facts.isGroup = true
        #expect(AppAction.botSettings.title(for: facts) == "Edit Group…")
        #expect(AppAction.pinChat.title(for: nil) == "Pin")
    }

    @Test func symbolsExist() {
        for action in AppAction.allCases {
            for symbol in [action.symbol, action.outline] {
                #if os(macOS)
                #expect(NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil, "\(action.rawValue): \(symbol)")
                #else
                #expect(UIImage(systemName: symbol) != nil, "\(action.rawValue): \(symbol)")
                #endif
            }
        }
    }
}

@Suite("Labels", .readsTheSource)
struct LabelTests {
    static let small: Set<String> = ["a", "an", "and", "as", "at", "by", "for", "from", "in", "into", "it", "its", "of", "on", "or", "the", "to", "with", "curl"]

    static func matches(_ pattern: String, in text: String) throws -> [[String]] {
        let re = try NSRegularExpression(pattern: pattern)
        let ns = text as NSString
        return re.matches(in: text, range: NSRange(location: 0, length: ns.length)).map { m in
            (1..<m.numberOfRanges).map { m.range(at: $0).location == NSNotFound ? "" : ns.substring(with: m.range(at: $0)) }
        }
    }

    @Test func buttonsAreTitles() throws {
        for (name, text) in try SourceFiles.swift() {
            for m in try Self.matches(#"(?:(?<![A-Za-z])(?:Button|Menu)\(|(?:Button.*|label: \{ )(?<![A-Za-z])Label\()"([^"\\]+)""#, in: text) {
                let words = m[0].split(separator: " ")
                for (i, word) in words.enumerated() where word.first?.isLowercase == true && !word.contains(".") && !word.hasPrefix("iPhone") {
                    #expect((i > 0 || word == "curl") && Self.small.contains(word.lowercased().trimmingCharacters(in: .punctuationCharacters)), "\(name): “\(m[0])” – write “\(word.capitalized)”")
                }
            }
        }
    }

    @Test func oneSymbolForOneName() throws {
        let free: Set<String> = ["Open"]
        var symbols: [String: [String: String]] = [:]
        for (name, text) in try SourceFiles.swift() {
            for m in try Self.matches(#"(?:Button|Menu)\("([^"\\]+)", systemImage: "([^"]+)""#, in: text) {
                let title = m[0].replacingOccurrences(of: "…", with: "")
                symbols[title, default: [:]][m[1]] = name
            }
        }
        for (title, used) in symbols where used.count > 1 && !free.contains(title) {
            Issue.record("“\(title)” has \(used.count) symbols: \(used.map { "\($0.key) (\($0.value))" }.sorted().joined(separator: ", "))")
        }
    }
}
