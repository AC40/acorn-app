import Foundation
#if os(macOS)
import Security
#endif

/// The folder the app shares with its extensions (share sheet, widgets).
/// It holds small JSON files and the items waiting in the share sheet's
/// outbox. **Never a token**: that stays in the keychain (`SharedCredentials`).
public struct SharedSpace: Sendable, Hashable {
    public let root: URL
    /// False when this build has no app group: the app then uses a folder of
    /// its own, and the extensions see nothing.
    public let isShared: Bool
    /// The app's own copy of the settings. The app group can come and go with
    /// the way a build is signed, and the app lock must not go off with it.
    let ownCopy: URL?

    public init(root: URL, isShared: Bool = true, ownCopy: URL? = nil) {
        self.root = root
        self.isShared = isShared
        self.ownCopy = ownCopy
    }

    /// Info.plist key with the name of the app group (it differs per platform).
    public static let groupKey = "AcornAppGroup"
    /// Info.plist key with the keychain group of the shared sign-in (iOS).
    public static let keychainGroupKey = "AcornKeychainGroup"

    /// The app group of this process, as its Info.plist names it.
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

    /// The JSON files. Each has one kind of writer, so nobody overwrites the
    /// change of another process.
    public enum File: String, Sendable {
        /// The app writes it: account, colors, lock settings.
        case settings
        /// Any process writes it: when the user last had Acorn open.
        case lastSeen = "last-seen"
        /// Any process writes it: what was shared with whom.
        case recents
        /// App and widgets write it: what the widgets show without a server.
        case glance
        /// App and share sheet write it: the names of the bots and groups.
        case chats
        /// The widgets write it: what became of the last tap on a button.
        case widgetAnswer = "widget-answer"
    }

    public func url(_ file: File) -> URL { root.appendingPathComponent(file.rawValue + ".json") }

    public func read<T: Decodable>(_ file: File, as: T.Type = T.self) -> T? {
        let copy = file == .settings ? ownCopy?.appendingPathComponent(file.rawValue + ".json") : nil
        guard let data = (try? Data(contentsOf: url(file))) ?? copy.flatMap({ try? Data(contentsOf: $0) }) else { return nil }
        return try? AcornJSON.decoder.decode(T.self, from: data)
    }

    @discardableResult
    public func write(_ value: some Encodable, to file: File) -> Bool {
        do {
            try makeFolder(root)
            let data = try AcornJSON.encoder.encode(value)
            try data.write(to: url(file), options: Self.writing)
            if file == .settings, let ownCopy {
                try? makeFolder(ownCopy)
                try? data.write(to: ownCopy.appendingPathComponent(file.rawValue + ".json"), options: Self.writing)
            }
            return true
        } catch { return false }
    }

    public func remove(_ file: File) { try? FileManager.default.removeItem(at: url(file)) }

    /// Readable once the device was unlocked after a restart: a widget on
    /// the Lock Screen needs it.
    static var writing: Data.WritingOptions {
        #if os(iOS)
        [.atomic, .completeFileProtectionUntilFirstUserAuthentication]
        #else
        .atomic
        #endif
    }

    func makeFolder(_ url: URL) throws {
        // Only this user may look inside.
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    }
}

/// What the extensions must know about the app. No secrets.
public struct SharedSettings: Codable, Hashable, Sendable {
    /// `ServerAccount.id` of the server the app shows.
    public var activeAccount: String?
    public var theme: String?
    /// "system", "light" or "dark".
    public var appearance: String?
    /// The text size chosen on the Mac, in per cent.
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
