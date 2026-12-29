import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Memory files")
struct MemoryFileTests {
    private func file(_ path: String, _ content: String = "", shared: Bool = false, inPrompt: Bool = true) -> MemoryFile {
        MemoryFile(id: path, path: path, shared: shared, content: content, updatedAt: Date(timeIntervalSince1970: 0), inPrompt: inPrompt)
    }

    @Test(arguments: [
        ("# Garden\n\nThe roses need water.\n", "Garden", "The roses need water."),
        ("### Garden ###\r\nRoses", "Garden", "Roses"),
        ("# C#\nA language", "C#", "A language"),
        ("# The **big** [plan](https://example.com) for `nas`\nText", "The big plan for nas", "Text"),
        ("# Only a heading", "Only a heading", ""),
        ("# Choir (says Email, 2026-12-29)\n\nMeets on Thursdays (says Email, 2026-12-29)", "Choir", "Meets on Thursdays (says Email, 2026-12-29)"),
        ("# What Kim (says so)", "What Kim (says so)", ""),
        ("Roses\n\n# Later", "Rose garden", "Roses\n\n# Later"),
        ("#roses are red", "Rose garden", "#roses are red"),
        ("####### Seven", "Rose garden", "####### Seven"),
        ("#   \nRoses", "Rose garden", "#   \nRoses"),
        ("", "Rose garden", ""),
    ])
    func theTitleIsTheOpeningHeadingOrTheName(content: String, title: String, body: String) {
        #expect(file("/memories/plants/rose-garden.md", content).titled == TitledNote(title: title, body: body))
    }

    @Test(arguments: [("/memories/notes.md", "Notes"), ("/memories/my_first-note.txt", "My first note"), ("/memories/v1.2.md", "V1.2"),
                      ("/memories/.hidden", "Hidden"), ("/memories/README", "README"), ("/memories/---.md", "/memories/---.md")])
    func aNameInWords(path: String, title: String) {
        #expect(file(path).titled.title == title)
    }

    @Test func theNewestFileOfAGroupComesFirst() {
        var old = file("/memories/garden.md"), new = file("/memories/notes.md"), shared = file("/memories/shared/home.md", shared: true)
        old.updatedAt = Date(timeIntervalSince1970: 100)
        new.updatedAt = Date(timeIntervalSince1970: 200)
        shared.updatedAt = Date(timeIntervalSince1970: 300)
        #expect(MemoryGroup.groups(of: [old, shared, new]).map { $0.files.map(\.titled.title) } == [["Notes", "Garden"], ["Home"]])
    }

    @Test func onlyAcornsOwnHeadingIsTranslated() {
        #expect(file("/memories/notes.md", "# Notes\n\n- Tea").titled.title == String(localized: "Notes"))
        #expect(file("/memories/shared/imported.md", "# From another assistant\n", shared: true).titled.title == String(localized: "From another assistant"))
        #expect(file("/memories/notes.md", "# My notes").titled.title == "My notes")
    }

    @Test func theFirstWordsHaveNoMarks() {
        #expect(file("/memories/a.md", "# A\n\n**Short** answers").titled.firstWords == "Short answers")
        #expect(file("/memories/a.md", "# A").titled.firstWords == nil)
    }

    @Test func foldersFollowTheTopAndSharedNotesComeLast() {
        let groups = MemoryGroup.groups(of: [
            file("/memories/projects/shelf.md"), file("/memories/notes.md"), file("/memories/old-people/ann.md"), file("/memories/projects/2027/school.md"),
            file("/memories/zebra.md"), file("/memories/projects/backup.md"), file("/memories/shared/house/bins.md", shared: true), file("/memories/shared/home.md", shared: true),
        ])
        #expect(groups.map(\.place) == [.top, .folder("Old people"), .folder("Projects"), .folder("Projects / 2027"), .shared])
        #expect(groups.map { $0.files.map(\.titled.title) } == [["Notes", "Zebra"], ["Ann"], ["Shelf", "Backup"], ["School"], ["Bins", "Home"]])
        #expect(MemoryGroup.groups(of: []).isEmpty)
    }

    @Test func aSearchLooksAtTheTitleAndTheText() {
        let f = file("/memories/people/lena.md", "# Lena Hoffmann\n\nLikes crème brûlée.")
        #expect(MemorySearch("lena BRULEE").matches(f) && MemorySearch("people").matches(f) && MemorySearch("  ").matches(f))
        #expect(!MemorySearch("lena tea").matches(f) && !MemorySearch("memories").matches(f))
    }

    @Test func theFolderSaysWhenRoomMatters() {
        #expect(!MemoryFolder(limit: 100, used: 80, files: []).isNearlyFull && MemoryFolder(limit: 100, used: 81, files: []).isNearlyFull)
        #expect(!MemoryFolder(limit: 0, used: 5, files: []).isNearlyFull)
        #expect(MemoryFolder(limit: 100, used: 1, files: [file("/memories/a.md"), file("/memories/b.md", inPrompt: false)]).outOfSight == 1)
    }

    @MainActor @Test func aChangeReachesTheBotsThatHaveTheFile() throws {
        let store = AcornStore(account: Fixtures.account, transport: ScriptedServer())
        func change(_ data: String) throws {
            store.apply(try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"memory.changed","data":\#(data),"seq":0}"#.utf8)).event)
        }
        let one = store.memoryTick(of: "b1"), two = store.memoryTick(of: "b2")
        try change(#"{"botId":"b1"}"#)
        #expect(store.memoryTick(of: "b1") != one && store.memoryTick(of: "b2") == two)
        try change(#"{"botId":null}"#)
        #expect(store.memoryTick(of: "b2") != two)
    }

    @MainActor @Test func whatThePageSends() async throws {
        let server = ScriptedServer()
        let answer = #"{"id":"m1","path":"/memories/notes.md","shared":false,"content":"x","updatedAt":"2026-12-22T03:30:00Z","inPrompt":true}"#
        server.on("POST /api/bots/b1/memory/notes", 201, answer)
        server.on("PATCH /api/memory-files/m1", 200, answer)
        let store = AcornStore(account: Fixtures.account, transport: server)
        let before = store.memoryTick(of: "b1")
        try await store.teach(bot: "b1", "The bins go out on Tuesday")
        try await store.saveMemoryFile(MemoryFile(id: "m1", path: "/memories/notes.md", content: "x", updatedAt: Date()), "# New", bot: "b1")
        #expect(server.bodies.map { String(decoding: $0, as: UTF8.self) } == [#"{"text":"The bins go out on Tuesday"}"#, ##"{"content":"# New"}"##])
        #expect(store.memoryTick(of: "b1") == before + 2)
    }
}
