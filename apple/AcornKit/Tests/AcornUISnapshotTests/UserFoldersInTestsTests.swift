import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("The folders of the user in a test")
struct UserFoldersInTestsTests {
    private func isInside(_ url: URL, _ folder: URL) -> Bool {
        url.standardizedFileURL.path.hasPrefix(folder.standardizedFileURL.path + "/")
    }

    private func account() -> ServerAccount {
        ServerAccount(serverURL: URL(string: "http://\(UUID().uuidString.lowercased()).example:7777")!, token: "t", deviceId: "d", serverName: "box")
    }

    @Test func aTestHasAFolderOfItsOwn() throws {
        let own = try #require(UserFolders.ofTest, "This program is not known as a test, and could change the recordings of the user")
        #expect(FileManager.default.fileExists(atPath: own.path))
        #expect(isInside(own, FileManager.default.temporaryDirectory))
        let account = account()
        defer { SnapshotCache.remove(for: account) }
        var places = [
            AppModel.recordingsDirectory, FilePreviewLoader.folder, SharedSpace.current.root,
            try #require(SnapshotCache.url(for: account)), try #require(SnapshotCache.threadsDirectory(for: account)), try #require(SnapshotCache.outboxDirectory(for: account)),
        ]
        #if os(macOS)
        places += [PhoneSetup.standardFile, PhoneInstaller().log, PhoneInstaller().workFolder]
        #endif
        for place in places {
            #expect(isInside(place, own), "\(place.path) belongs to the user")
            #expect(!isInside(place, .applicationSupportDirectory) && !isInside(place, .libraryDirectory), "\(place.path) belongs to the user")
        }
    }

    @Test func anAppModelWritesOnlyThere() async throws {
        let own = try #require(UserFolders.ofTest), account = account()
        let sound = own.appendingPathComponent("\(UUID().uuidString).m4a")
        try Data(repeating: 1, count: 64).write(to: sound)
        let app = AppModel(credentials: InMemoryCredentialStore([account]), transport: FixtureTransport())
        let store = try #require(app.store)
        defer {
            store.stop()
            SnapshotCache.remove(for: account)
        }
        let threads = try #require(store.threadCacheDirectory), outbox = try #require(store.outboxDirectory)
        #expect(isInside(threads, own) && isInside(outbox, own))
        let job = try await app.recordings.add(file: sound, title: "Test", contentType: "audio/mp4", durationMs: 1000, recordedAt: nil)
        #expect(FileManager.default.fileExists(atPath: own.appendingPathComponent("Library/Application Support/Acorn/Recordings/jobs.json").path))
        app.recordings.discard(job)
    }

    @Test func theFoldersOfEndedTestsGoAndNothingElse() throws {
        let all = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-sweep-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: all) }
        for name in ["99999999", String(getpid()), "Recordings", "-1", "0"] {
            try FileManager.default.createDirectory(at: all.appendingPathComponent(name), withIntermediateDirectories: true)
        }
        UserFolders.removeFoldersOfEndedTests(in: all)
        #expect(try Set(FileManager.default.contentsOfDirectory(atPath: all.path)) == [String(getpid()), "Recordings", "-1", "0"])
    }

    #if os(macOS)
    @Test func theInstalledAppIsNeverATest() {
        let asked = ["XCTestConfigurationFilePath": "/tmp/x"], tools = URL(fileURLWithPath: "/usr/libexec/swift/pm")
        for bundle in ["/Applications/Acorn.app", "/Applications/Acorn.app/Contents/PlugIns/AcornShare.appex"] {
            #expect(!TestProgram.isTest("xctest", environment: asked, hasXCTest: true, bundle: URL(fileURLWithPath: bundle)))
        }
        #expect(!TestProgram.isTest("Acorn", environment: [:], hasXCTest: false, bundle: tools))
        #expect(TestProgram.isTest("swiftpm-testing-helper", environment: [:], hasXCTest: false, bundle: tools))
        #expect(TestProgram.isTest("Acorn", environment: asked, hasXCTest: false, bundle: tools))
    }

    @Test func theSettingsOfATestAreNotThoseOfTheApp() {
        #expect(Bundle.main.bundleIdentifier?.hasPrefix("app.acorn") != true)
    }
    #endif

    @Test(.readsTheSource) func onlyOnePlaceNamesTheFoldersOfTheUser() throws {
        let known = [
            "AcornKit/Sources/AcornKit/System/SharedSpace.swift": 1,
            "AcornKit/Sources/AcornKit/System/PhoneInstaller.swift": 1,
            "AcornKit/Sources/AcornUI/Bots/BotFileViews.swift": 1,
            "AcornModules/Sources/AcornComputer/AppActions.swift": 1,
            "AcornModules/Sources/AcornComputer/ComputerExecutor.swift": 3,
        ]
        for folder in ["AcornKit/Sources", "AcornModules/Sources", "Apps"] {
            for (name, text) in try SourceFiles.swift(in: folder) where name != "AcornWire/UserFolders.swift" {
                let named = text.matches(of: /\.(applicationSupport|library|caches|document|documents|downloads|movies|music|pictures|desktop|home)Directory\b|homeDirectoryForCurrentUser|NSHomeDirectory\(|\.containerURL\(/).count
                #expect(named == known["\(folder)/\(name)"] ?? 0, "\(folder)/\(name): use UserFolders, which has a folder of its own in a test")
            }
        }
    }
}
