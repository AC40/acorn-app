import Foundation
#if os(macOS)
import Security
#endif

public protocol TokenFreeContent: Encodable {}

public struct SharedSpace: Sendable, Hashable {
    public let root: URL
    public let isShared: Bool
    let ownCopy: URL?

    public init(root: URL, isShared: Bool = true, ownCopy: URL? = nil) {
        self.root = root
        self.isShared = isShared
        self.ownCopy = ownCopy
    }

    public static let groupKey = "AcornAppGroup"
    public static let keychainGroupKey = "AcornKeychainGroup"

    public static let current: SharedSpace = {
        let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first ?? FileManager.default.temporaryDirectory
        let own = support.appendingPathComponent("Acorn/Shared", isDirectory: true)
        if let group = Bundle.main.object(forInfoDictionaryKey: groupKey) as? String, !group.isEmpty, mayUse(group),
           let url = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: group) {
            let isApp = Bundle.main.bundleURL.pathExtension == "app"
            return SharedSpace(root: url.appendingPathComponent("Acorn", isDirectory: true), ownCopy: isApp ? own : nil)
        }
        return SharedSpace(root: own, isShared: false)
    }()

    /// macOS names a folder for any group, also to an app without the right
    /// to it, and then asks the user whether the app may read there. So a
    /// build that is not signed for the group must not try.
    private static func mayUse(_ group: String) -> Bool {
        #if os(macOS)
        guard let me = SecTaskCreateFromSelf(nil),
              let groups = SecTaskCopyValueForEntitlement(me, "com.apple.security.application-groups" as CFString, nil) as? [String] else { return false }
        return groups.contains(group)
        #else
        return true
        #endif
    }

    public enum File: String, Sendable {
        case settings
        case lastSeen = "last-seen"
        case recents
        case glance
        case chats
        case widgetAnswer = "widget-answer"
    }

    public func url(_ file: File) -> URL { root.appendingPathComponent(file.rawValue + ".json") }

    public func read<T: Decodable>(_ file: File, as: T.Type = T.self) -> T? {
        let copy = file == .settings ? ownCopy?.appendingPathComponent(file.rawValue + ".json") : nil
        guard let data = (try? Data(contentsOf: url(file))) ?? copy.flatMap({ try? Data(contentsOf: $0) }) else { return nil }
        return try? AcornJSON.decoder.decode(T.self, from: data)
    }

    @discardableResult
    public func write(_ value: some TokenFreeContent, to file: File) -> Bool {
        guard let data = try? AcornJSON.encoder.encode(value) else { return false }
        return put(data, in: file)
    }

    @discardableResult
    public func writeSettingsFromApp(_ settings: SharedSettings) -> Bool {
        guard let data = try? AcornJSON.encoder.encode(settings), put(data, in: .settings) else { return false }
        if let ownCopy {
            try? makeFolder(ownCopy)
            try? data.write(to: ownCopy.appendingPathComponent(File.settings.rawValue + ".json"), options: Self.writing)
        }
        return true
    }

    private func put(_ data: Data, in file: File) -> Bool {
        do {
            try makeFolder(root)
            try data.write(to: url(file), options: Self.writing)
            return true
        } catch { return false }
    }

    public func remove(_ file: File) { try? FileManager.default.removeItem(at: url(file)) }

    static var writing: Data.WritingOptions {
        #if os(iOS)
        [.atomic, .completeFileProtectionUntilFirstUserAuthentication]
        #else
        .atomic
        #endif
    }

    func makeFolder(_ url: URL) throws {
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    }
}

public struct SharedSettings: Codable, Hashable, Sendable {
    public var activeAccount: String?
    public var theme: String?
    public var appearance: String?
    public var textScale: Int?
    @Lenient public var lock: AppLockSettings

    public init(activeAccount: String? = nil, theme: String? = nil, appearance: String? = nil, textScale: Int? = nil, lock: AppLockSettings = AppLockSettings()) {
        self.activeAccount = activeAccount
        self.theme = theme
        self.appearance = appearance
        self.textScale = textScale
        self.lock = lock
    }
}

extension SharedSpace {
    public var settings: SharedSettings { read(.settings) ?? SharedSettings() }
}
