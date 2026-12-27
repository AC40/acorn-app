#if os(macOS)
import AcornBlob
import AcornTangram
import AppKit
import Pictures
import SwiftUI
import Testing
@testable import AcornComputer

@Suite("Computer overlay rendering")
@MainActor
struct OverlaySnapshotTests {
    let nova = ComputerBotAppearance(name: "Nova", colors: TangramColor.standard.map(\.color), seed: 7)
    let finch = ComputerBotAppearance(name: "Finch", colors: ["#16C2A3", "#3B82F6", "#A3E635"].compactMap { TangramColor(hex: $0)?.color }, seed: 42)

    private func desk<V: View>(_ content: V) -> some View {
        ZStack(alignment: .top) {
            LinearGradient(colors: [Color(red: 0.16, green: 0.2, blue: 0.32), Color(red: 0.42, green: 0.3, blue: 0.45)],
                           startPoint: .topLeading, endPoint: .bottomTrailing)
            content
        }
    }

    /// A bot that acts now, or acted a moment ago.
    private func safety(_ bot: ComputerBotAppearance, _ action: ComputerAction, _ params: [String: JSONValue] = [:],
                        running: Bool = false, stopped: Bool = false) throws -> ComputerSafety {
        let s = ComputerSafety(isEnabled: true)
        s.showsIndicator = false
        s.appearance = { _, _ in bot }
        let entry = try s.begin(ComputerCommand(action, params), action, botId: bot.name, botName: bot.name)
        if !running { s.end(entry, outcome: .succeeded) }
        if stopped { s.stopAll() }
        return s
    }

    private func panel(_ safety: ComputerSafety) -> some View { ComputerOverlayView(safety: safety, isStill: true, onStop: {}) }

    /// The user reads from the panel what a bot does: none may look like another one.
    @Test func everyStateLooksDifferent() throws {
        let holding = try safety(nova, .type, ["text": "Quarterly report draft"], running: true)
        holding.escapeHoldProgress = 0.6
        let cases: [(String, ComputerSafety)] = [
            ("click", try safety(nova, .click, ["x": 512, "y": 300], running: true)),
            ("clicked", try safety(nova, .click, ["x": 512, "y": 300])),
            ("type", try safety(nova, .type, ["text": "Quarterly report draft"], running: true)),
            ("esc", holding),
            ("shell", try safety(finch, .shell, ["command": "git status && swift build -c release 2>&1 | tail -20"])),
            ("stopped", try safety(nova, .click, ["x": 512, "y": 300], stopped: true)),
        ]
        var seen: [(name: String, picture: Snapshot)] = []
        for (name, state) in cases {
            let now = try Snapshot(of: desk(panel(state)), size: CGSize(width: 520, height: 140), name: "computer-overlay-\(name)")
            let same = seen.first { $0.picture.looksLike(now) }?.name
            #expect(same == nil, "\(name) looks like \(same ?? "")")
            seen.append((name, now))
        }
    }

    /// The panel gets the size it asks for, so larger text makes it wider.
    @Test func thePanelGrowsWithTheText() throws {
        defer { TextScale.current = 1 }
        for stopped in [false, true] {
            let state = try safety(nova, .type, ["text": "Quarterly report draft"], running: !stopped, stopped: stopped)
            func size(_ scale: CGFloat) throws -> CGSize {
                TextScale.current = scale
                _ = try Snapshot(of: desk(panel(state)), size: CGSize(width: 700, height: 180), name: "computer-overlay-\(Int(scale * 100))\(stopped ? "-stopped" : "")")
                return NSHostingController(rootView: panel(state)).sizeThatFits(in: CGSize(width: 2000, height: 2000))
            }
            let normal = try size(1), large = try size(1.5)
            #expect(large.width > normal.width + 100)
        }
    }

    @Test func theGlowSaysThatItIsStopped() throws {
        func glow(stopped: Bool) throws -> Snapshot {
            let state = try safety(nova, .screenshot, running: !stopped, stopped: stopped)
            return try Snapshot(of: desk(ScreenGlowView(safety: state, frozenTime: 4.2)), size: CGSize(width: 1280, height: 800), name: "computer-screen-glow\(stopped ? "-stopped" : "")")
        }
        #expect(try !glow(stopped: false).looksLike(glow(stopped: true)))
    }

    /// A glow that SwiftUI plays costs a whole core, also in a window that is hidden.
    @Test func theRenderServerPlaysTheGlow() {
        let glow = GlowHost(frame: CGRect(x: 0, y: 0, width: 640, height: 400))
        glow.show(colors: nova.colors, stopped: false)
        glow.layoutSubtreeIfNeeded()
        #expect(glow.soft.contents != nil)
        for part in [glow.gradient, glow.soft] { #expect(part.animation(forKey: "glow")?.repeatCount == .infinity) }
    }

    @Test func noGlowIsLeftWhenTheBotIsDone() {
        let safety = ComputerSafety(isEnabled: true)
        let indicator = ComputerIndicator(safety: safety)
        let before = OverlayWindows.ids
        indicator.makeGlowWindows(safety) // made, never shown
        #expect(indicator.glowWindows.count == NSScreen.screens.count)
        indicator.hide()
        #expect(indicator.glowWindows.isEmpty)
        #expect(OverlayWindows.ids == before)
    }
}
#endif
