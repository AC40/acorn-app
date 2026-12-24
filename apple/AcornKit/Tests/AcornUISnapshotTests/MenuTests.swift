import AcornFixtures
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

/// The menus say the same as the keys, the palette and the app itself.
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

    /// Long menus are not read. A new item needs a place in a short group or a menu of its own.
    @Test func menusStayShort() {
        for menu in AppMenu.allCases {
            #expect(menu.actions.count <= 18, "\(menu.rawValue) has \(menu.actions.count) items")
            // The pages of the sidebar are the one long group.
            for group in menu.groups where group.first != .inbox {
                #expect(group.count <= 5, "a group of \(menu.rawValue) has \(group.count) items")
            }
        }
    }

    @Test func whatIsGreyIsWhatCannotRun() async {
        let app = await Stage.app()
        let store = app.store!
        for place in [SidebarItem.inbox, .files, .bot(store.bots[0].id)] + store.groups.prefix(1).map({ .group($0.id) }) {
            app.selection = place
            let menu = MenuState(app: app, showsSidebar: true)
            for action in AppAction.allCases {
                #expect(menu.enabled.contains(action) == app.canPerform(action), "\(action.rawValue) at \(place)")
            }
        }
        // ⌘F finds files on the Files page: the menu says so too.
        app.selection = .files
        #expect(MenuState(app: app, showsSidebar: true).enabled.contains(.find))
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
        // Without a chat the plain names.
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

/// The words and symbols of buttons and menu items, read from the source.
@Suite("Labels")
struct LabelTests {
    /// Small words that stay small inside a title.
    static let small: Set<String> = ["a", "an", "and", "as", "at", "by", "for", "from", "in", "into", "it", "its", "of", "on", "or", "the", "to", "with", "curl"]

    static func sources() throws -> [(name: String, text: String)] {
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Sources/AcornUI")
        // On a device the sources are not there.
        guard FileManager.default.fileExists(atPath: root.path) else { return [] }
        let files = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil)?.compactMap { $0 as? URL } ?? []
        return try files.filter { $0.pathExtension == "swift" }.map { (String($0.path.dropFirst(root.path.count + 1)), try String(contentsOf: $0, encoding: .utf8)) }
    }

    static func matches(_ pattern: String, in text: String) throws -> [[String]] {
        let re = try NSRegularExpression(pattern: pattern)
        let ns = text as NSString
        return re.matches(in: text, range: NSRange(location: 0, length: ns.length)).map { m in
            (1..<m.numberOfRanges).map { m.range(at: $0).location == NSNotFound ? "" : ns.substring(with: m.range(at: $0)) }
        }
    }

    /// "Try Again", not "Try again": buttons and menu items are titles, as in macOS and iOS.
    @Test func buttonsAreTitles() throws {
        for (name, text) in try Self.sources() {
            for m in try Self.matches(#"(?:(?<![A-Za-z])(?:Button|Menu)\(|(?:Button.*|label: \{ )(?<![A-Za-z])Label\()"([^"\\]+)""#, in: text) {
                let words = m[0].split(separator: " ")
                for (i, word) in words.enumerated() where word.first?.isLowercase == true && !word.contains(".") && !word.hasPrefix("iPhone") {
                    // A command is written as it is typed.
                    #expect((i > 0 || word == "curl") && Self.small.contains(word.lowercased().trimmingCharacters(in: .punctuationCharacters)), "\(name): “\(m[0])” – write “\(word.capitalized)”")
                }
            }
        }
    }

    /// The same words have the same symbol wherever they stand.
    @Test func oneSymbolForOneName() throws {
        // What "Open" opens differs, and the symbol says what it is.
        let free: Set<String> = ["Open"]
        var symbols: [String: [String: String]] = [:]
        for (name, text) in try Self.sources() {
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
