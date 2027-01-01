import AcornFixtures
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("What's New")
struct WhatsNewTests {
    static let markdown = """
    **Update:** run `acorn update`.

    ## New

    - **Calls:** say a bot's name once. [More](https://example.com)
    - **All** bots can listen,
      also at night.

    ## Better

    - The sidebar fits.

    ## Install

    ```bash
    ## not a heading
    curl x | bash
    ```
    """

    static var notes: ReleaseNotes { ReleaseNotes(version: "0.4.0", markdown: markdown)! }

    @Test func onlyNewsIsLeft() {
        let n = Self.notes
        #expect(n.sections.map(\.title) == ["New", "Better"])
        #expect(n.sections[0].points[0] == .init(title: "Calls", text: "Say a bot's name once. [More](https://example.com)"))
        #expect(n.sections[0].points[1] == .init(title: "", text: "**All** bots can listen, also at night."))
        #expect(ReleaseNotes(version: "0.2.0", markdown: "The first version.\n\n```bash\ncurl\n```\n") == nil)
    }

    @Test func everyVersionCanShowItsNews() {
        let files = ["0.4.0": Self.markdown, "0.4.1": "## Fixed\n\n- One thing.", "0.4.2": "Only words before the news.", "next": "## New\n\n- Still coming."]
        func shown(_ version: String, without gone: String? = nil) -> ReleaseNotes? {
            let left = files.filter { $0.key != gone }
            return ReleaseNotes.latest(for: version, among: Array(left.keys)) { left[$0] }
        }
        #expect(shown("0.4.0")?.version == "0.4.0")
        #expect(shown("0.4.3-nightly.12")?.sections.first?.points.first?.text == "Still coming.", "A nightly shows what comes next")
        #expect(shown("0.4.3-nightly.12", without: "next")?.version == "0.4.1", "Without next, the newest release with news")
        #expect(shown("0.4.3")?.version == "0.4.1", "A release without notes still shows the last news")
        #expect(shown("0.3.9") == nil)
    }

    @Test func oncePerUpdateAndNeverOnAFirstInstall() {
        #expect(!WhatsNew.isDue("0.4.0", seen: nil, updated: false))
        #expect(WhatsNew.isDue("0.4.0", seen: nil, updated: true))
        #expect(WhatsNew.isDue("0.4.0", seen: "0.3.0", updated: true))
        #expect(!WhatsNew.isDue("0.4.0", seen: "0.4.0", updated: true))
        #expect(!WhatsNew.isDue("0.4.0", seen: "0.5.0", updated: true), "An older version again has no news")
    }

    @Test func aFirstInstallIsNoted() async {
        let suite = "whats-new-first-\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defaults.removePersistentDomain(forName: suite)
        let app = await Stage.app()
        app.wasUsedBefore = false
        await app.offerWhatsNew(Self.notes, version: "0.4.0", defaults: defaults, pause: .milliseconds(1))
        #expect(!app.showsWhatsNew && defaults.string(forKey: WhatsNew.key) == "0.4.0")
        defaults.removePersistentDomain(forName: suite)
    }

    @Test func afterAnUpdateTheNotesComeOnceAtTheFirstQuietMoment() async {
        let suite = "whats-new-update-\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defaults.removePersistentDomain(forName: suite)
        defaults.set("0.3.0", forKey: WhatsNew.key)
        let app = await Stage.app()
        var asked = 0
        func offer() async {
            await app.offerWhatsNew(Self.notes, version: "0.4.0", defaults: defaults, pause: .milliseconds(1)) {
                asked += 1
                #expect(!app.showsWhatsNew)
                return asked == 2
            }
        }
        await offer()
        #expect(app.showsWhatsNew && asked == 2 && defaults.string(forKey: WhatsNew.key) == "0.4.0")
        app.showsWhatsNew = false
        await offer()
        #expect(!app.showsWhatsNew && asked == 2, "Once for each version")
        defaults.removePersistentDomain(forName: suite)
    }

    @Test func itWaitsWhileSomethingIsOpen() async {
        let suite = "whats-new-busy-\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defaults.removePersistentDomain(forName: suite)
        let app = await Stage.app()
        app.wasUsedBefore = true
        app.showsCommandPalette = true
        await app.offerWhatsNew(Self.notes, version: "0.4.0", defaults: defaults, pause: .milliseconds(1))
        #expect(!app.showsWhatsNew && defaults.string(forKey: WhatsNew.key) == nil, "The next start tries again")
        defaults.removePersistentDomain(forName: suite)
    }
}

@Suite("Pictures of What's New", .pictures)
struct WhatsNewPictures {
    @Test func pictures() async {
        let p = Snapshot.platform
        await Snapshot.record("\(p)-whats-new", size: p == "macos" ? CGSize(width: 540, height: 620) : Stage.sheet) { WhatsNewSheet(notes: WhatsNewTests.notes) }
    }
}
