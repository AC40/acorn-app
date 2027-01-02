import AcornKit
import Foundation
import Observation
#if os(macOS)
import AppKit
import Security
#endif

@MainActor @Observable
public final class AppUpdate {
    public static let shared = AppUpdate()

    public private(set) var latest: String? { didSet { if latest != oldValue { remember() } } }
    public private(set) var since: Date?
    @ObservationIgnored private var looked: Date?
    public private(set) var isLooking = false
    public private(set) var isInstalling = false
    public var error: AcornError?
    @ObservationIgnored private var release: AcornRelease
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var clock: Task<Void, Never>?

    public init(release: AcornRelease = .current, latest: String? = nil, defaults: UserDefaults = .standard) {
        self.release = release
        self.defaults = defaults
        nightlies = Self.chosen(defaults)
        self.release.nightlies = nightlies
        self.latest = latest
        remember()
    }

    static let sinceKey = "update.since"

    private func remember() {
        guard let latest else { return }
        let parts = UserDefaults.standard.string(forKey: Self.sinceKey)?.split(separator: "|") ?? []
        if parts.count == 2, parts[0] == latest, let at = Double(parts[1]) { since = Date(timeIntervalSinceReferenceDate: at) } else {
            since = .now
            UserDefaults.standard.set("\(latest)|\(Date.now.timeIntervalSinceReferenceDate)", forKey: Self.sinceKey)
        }
    }

    static let nightliesKey = "update.nightlies", answersKey = "update.nightlies.answers"
    public private(set) var nightlies = false
    public private(set) var question: Bool?
    @ObservationIgnored private var server: (id: String, nightlies: Bool)?

    private static func chosen(_ defaults: UserDefaults) -> Bool {
        let own = AcornRelease.isNightly(DeviceFacts.appVersion)
        #if os(macOS)
        return defaults.object(forKey: nightliesKey) as? Bool ?? own
        #else
        return own
        #endif
    }

    public func serverChose(nightlies: Bool, server id: String) {
        #if os(macOS)
        server = (id, nightlies)
        var answers = defaults.dictionary(forKey: Self.answersKey) as? [String: Bool] ?? [:]
        if nightlies == self.nightlies, answers.removeValue(forKey: id) != nil { defaults.set(answers, forKey: Self.answersKey) }
        question = nightlies == self.nightlies || answers[id] == nightlies ? nil : nightlies
        #endif
    }

    public func answer(follow: Bool) async {
        guard let question else { return }
        await setNightlies(follow ? question : nightlies)
    }

    public func setNightlies(_ on: Bool) async {
        if let server, server.nightlies != on {
            var answers = defaults.dictionary(forKey: Self.answersKey) as? [String: Bool] ?? [:]
            answers[server.id] = server.nightlies
            defaults.set(answers, forKey: Self.answersKey)
        }
        question = nil
        guard on != nightlies else { return }
        nightlies = on
        release.nightlies = on
        defaults.set(on, forKey: Self.nightliesKey)
        latest = nil
        looked = nil
        await lookIfDue()
    }

    public static let settingKey = "update.look"
    static var isOn: Bool { UserDefaults.standard.object(forKey: settingKey) as? Bool ?? true }

    public func newer(than version: String) -> String? { latest.flatMap { AcornRelease.isNewer($0, than: version) ? $0 : nil } }

    public func start() {
        guard clock == nil else { return }
        clock = Task { [weak self] in
            try? await Task.sleep(for: .seconds(15))
            while !Task.isCancelled {
                await self?.lookIfDue()
                try? await Task.sleep(for: .seconds(60))
                await self?.lookIfDue()
                try? await Task.sleep(for: .seconds(Self.every))
            }
        }
    }

    #if os(iOS)
    static let every: TimeInterval = 900
    #else
    static let every: TimeInterval = 3_600
    #endif

    static func isDue(looked: Date?, now: Date) -> Bool { looked.map { now.timeIntervalSince($0) >= every } ?? true }

    public func lookIfDue(now: Date = .now) async {
        guard Self.isOn, !Demo.isOn, Self.isDue(looked: looked, now: now) else { return }
        await look(quiet: true)
    }

    public func look(quiet: Bool = false) async {
        guard !isLooking else { return }
        isLooking = true
        defer { isLooking = false }
        if !quiet { error = nil }
        do {
            let asked = release.nightlies, new = try await release.latest()
            guard asked == release.nightlies else { return }
            latest = new
            looked = .now
        } catch { if !quiet { self.error = AcornError.from(error) } }
    }

    static var waitingText: String { String(localized: "Close the open dialog or stop the recording. Acorn then starts again by itself.") }

    #if os(macOS)
    public private(set) var isWaiting = false
    @ObservationIgnored private var isReplaced = false
    @ObservationIgnored var isBlocked: @MainActor () -> Bool = { AppRestart.isBlocked || UpdateNotice.shared.isBusyHere() }

    public func install() async {
        guard !isInstalling else { return }
        isInstalling = true
        error = nil
        defer { isInstalling = false }
        do {
            let here = Bundle.main.bundleURL
            if !isReplaced {
                guard !here.path.contains("/AppTranslocation/"), !here.path.hasPrefix("/Volumes/"), FileManager.default.isWritableFile(atPath: here.deletingLastPathComponent().path) else {
                    throw AcornError(code: "update_place", message: String(localized: "Acorn cannot update itself in this place."), hint: String(localized: "Quit Acorn, move it into the Applications folder, and open it there."))
                }
                let folder = try FileManager.default.url(for: .itemReplacementDirectory, in: .userDomainMask, appropriateFor: here, create: true)
                defer { try? FileManager.default.removeItem(at: folder) }
                let zip = try await release.download("Acorn-mac.zip", into: folder, oldest: DeviceFacts.appVersion)
                let new = try await Self.unpack(zip, into: folder)
                try Self.checkSigner(of: new)
                try await replaceWhenFree(here, with: new)
            }
            try await waitUntilFree()
            try AppRestart.now(here)
        } catch is CancellationError {
        } catch { self.error = AcornError.from(error) }
    }

    func replaceWhenFree(_ running: URL, with new: URL, look: Duration = .milliseconds(500)) async throws {
        try await waitUntilFree(look: look)
        _ = try FileManager.default.replaceItemAt(running, withItemAt: new)
        isReplaced = true
    }

    func waitUntilFree(look: Duration = .milliseconds(500)) async throws {
        defer { isWaiting = false }
        while isBlocked() {
            isWaiting = true
            try await Task.sleep(for: look)
        }
    }

    @concurrent private static func unpack(_ zip: URL, into folder: URL) async throws -> URL {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/bin/ditto")
        p.arguments = ["-x", "-k", zip.path, folder.appendingPathComponent("new").path]
        try p.run()
        p.waitUntilExit()
        let app = folder.appendingPathComponent("new/Acorn.app", isDirectory: true)
        guard p.terminationStatus == 0, FileManager.default.fileExists(atPath: app.path) else {
            throw AcornError(code: "bad_release", message: String(localized: "The new version could not be unpacked."), hint: String(localized: "Try again."))
        }
        return app
    }

    struct SignerFault: Error, CustomStringConvertible {
        var step: String, status: OSStatus
        var detail: String?
        var description: String {
            let words = SecCopyErrorMessageString(status, nil) as String? ?? "unknown" // stays English
            return "\(step): \(status) (\(words))" + (detail.map { ", \($0)" } ?? "")
        }
    }

    static func checkSigner(of app: URL, me: () -> (OSStatus, SecCode?) = { var c: SecCode?; return (SecCodeCopySelf([], &c), c) }) throws {
        let rule: SecRequirement
        do { rule = try ownRule(me) } catch {
            AppRestart.log.error("The signature of the running app cannot be read: \(String(describing: error), privacy: .public)") // stays English
            throw AcornError(code: "update_self", message: String(localized: "Acorn changed on the disk while it was open, so it cannot check the new version."), hint: String(localized: "Quit Acorn and open it again."))
        }
        do { try check(app, rule) } catch {
            AppRestart.log.error("The new version was refused: \(String(describing: error), privacy: .public)") // stays English
            throw AcornError(code: "update_signer", message: String(localized: "The new version is not signed by the maker of this one, so it was not installed."), hint: String(localized: "Download Acorn again from its website."))
        }
    }

    static func ownRule(_ me: () -> (OSStatus, SecCode?)) throws -> SecRequirement {
        let (status, me) = me()
        let code = try found("SecCodeCopySelf", status, me)
        var own: SecStaticCode?, rule: SecRequirement?
        let file = try found("SecCodeCopyStaticCode", SecCodeCopyStaticCode(code, [], &own), own)
        return try found("SecCodeCopyDesignatedRequirement", SecCodeCopyDesignatedRequirement(file, [], &rule), rule)
    }

    static func check(_ app: URL, _ rule: SecRequirement) throws {
        var new: SecStaticCode?, why: Unmanaged<CFError>?
        let file = try found("SecStaticCodeCreateWithPath", SecStaticCodeCreateWithPath(app as CFURL, [], &new), new)
        let status = SecStaticCodeCheckValidityWithErrors(file, SecCSFlags(rawValue: kSecCSCheckAllArchitectures | kSecCSCheckNestedCode | kSecCSStrictValidate), rule, &why)
        let error = why?.takeRetainedValue()
        guard status == errSecSuccess else { throw SignerFault(step: "SecStaticCodeCheckValidity", status: status, detail: error.map { String(describing: $0) }) }
    }

    private static func found<T>(_ step: String, _ status: OSStatus, _ value: T?) throws -> T {
        guard status == errSecSuccess, let value else { throw SignerFault(step: step, status: status) }
        return value
    }
    #endif
}
