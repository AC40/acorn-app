import Foundation

public enum TestProgram {
    public static let isRunning = isTest(ProcessInfo.processInfo.processName, environment: ProcessInfo.processInfo.environment,
                                         hasXCTest: NSClassFromString("XCTestCase") != nil, bundle: Bundle.main.bundleURL)

    public static func isTest(_ name: String, environment: [String: String], hasXCTest: Bool, bundle: URL) -> Bool {
        #if os(macOS)
        if ["app", "appex"].contains(bundle.pathExtension) { return false }
        #endif
        return ["swiftpm-testing-helper", "xctest"].contains(name) || environment["XCTestConfigurationFilePath"] != nil || hasXCTest
    }
}

public enum UserFolders {
    public static let ofTest: URL? = TestProgram.isRunning ? makeFolderOfTest() : nil

    public static var support: URL { ofTest?.appendingPathComponent("Library/Application Support", isDirectory: true) ?? URL.applicationSupportDirectory }
    public static var library: URL { ofTest?.appendingPathComponent("Library", isDirectory: true) ?? URL.libraryDirectory }
    public static var temporary: URL { ofTest?.appendingPathComponent("tmp", isDirectory: true) ?? FileManager.default.temporaryDirectory }
    #if os(macOS)
    public static var home: URL { ofTest ?? FileManager.default.homeDirectoryForCurrentUser }
    #endif

    private static func makeFolderOfTest() -> URL {
        let all = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-tests", isDirectory: true)
        removeFoldersOfEndedTests(in: all)
        let own = all.appendingPathComponent(String(getpid()), isDirectory: true)
        try? FileManager.default.removeItem(at: own)
        try! FileManager.default.createDirectory(at: own, withIntermediateDirectories: true)
        atexit { if let own = UserFolders.ofTest { try? FileManager.default.removeItem(at: own) } }
        return own
    }

    public static func removeFoldersOfEndedTests(in all: URL) {
        for name in (try? FileManager.default.contentsOfDirectory(atPath: all.path)) ?? [] {
            guard let id = pid_t(name), id > 0, kill(id, 0) != 0, errno == ESRCH else { continue }
            try? FileManager.default.removeItem(at: all.appendingPathComponent(name))
        }
    }
}
