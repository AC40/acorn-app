import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Connection catalog")
struct CatalogTests {
    @Test func protocolShapeMatchesExistingConnections() throws {
        let catalog = Fixtures.decode([ConnectionTemplate].self, "catalog")
        let connections = Fixtures.decode([Connection].self, "connections")
        let github = try #require(catalog.first { $0.id == "github" })
        #expect(github.secrets == ["GITHUB_TOKEN"])
        #expect(github.auth == .header)
        #expect(connections.contains { github.matches($0) })
        let playwright = try #require(catalog.first { $0.id == "playwright" })
        #expect(playwright.transport == .stdio)
        #expect(!connections.contains { playwright.matches($0) })
    }

    @Test func whatTheUserTypesReachesEveryValue() throws {
        let json = #"""
        {"id":"imap","name":"Email","description":"","icon":null,"auth":"env","secrets":["IMAP_PASSWORD"],"docsUrl":null,
         "input":{"name":"Email","transport":"stdio","command":"npx","args":["-y","pkg","{{input:folder}}"],"botIds":null,
                  "env":[{"name":"IMAP_HOST","value":"{{input:host}}"},{"name":"IMAP_PASSWORD","secretRef":"IMAP_PASSWORD"}]},
         "needs":[{"kind":"input","id":"folder","label":"Folder","description":""},{"kind":"input","id":"host","label":"Server","description":""},
                  {"kind":"secret","id":"IMAP_PASSWORD","label":"Password","description":""}]}
        """#
        let t = try AcornJSON.decoder.decode(ConnectionTemplate.self, from: Data(json.utf8))
        #expect(t.inputNeeds.map(\.id) == ["folder", "host"] && t.secrets == ["IMAP_PASSWORD"])
        let filled = t.filledInput(["folder": "/srv/shared", "host": "imap.example.org"])
        #expect(filled.args?.last == "/srv/shared")
        #expect(filled.env == [NameValue(name: "IMAP_HOST", value: "imap.example.org"), NameValue(name: "IMAP_PASSWORD", secretRef: "IMAP_PASSWORD")])
    }
}
