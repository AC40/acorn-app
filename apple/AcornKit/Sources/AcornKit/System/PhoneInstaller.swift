#if os(macOS)
import CryptoKit
import Foundation

/// An iPhone or iPad this Mac knows.
public struct ApplePhone: Codable, Hashable, Identifiable, Sendable {
    /// The id `devicectl` uses.
    public var id: String
    /// The id Apple's signing service uses.
    public var udid: String
    public var name: String
    public var model: String
    public var system: String
    public var developerMode: Bool
    public var paired: Bool
    /// Connected by cable, or in the same network.
    public var reachable: Bool

    public init(id: String, udid: String, name: String, model: String, system: String, developerMode: Bool, paired: Bool, reachable: Bool) {
        self.id = id
        self.udid = udid
        self.name = name
        self.model = model
        self.system = system
        self.developerMode = developerMode
        self.paired = paired
        self.reachable = reachable
    }
}

/// A signing team of an Apple account that Xcode is signed in to.
public struct AppleTeam: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var isFree: Bool

    public init(id: String, name: String, isFree: Bool) {
        self.id = id
        self.name = name
        self.isFree = isFree
    }
}

/// What was put on a phone, and until when iOS starts it.
public struct PhoneInstall: Codable, Hashable, Sendable {
    public var phone: ApplePhone
    public var team: AppleTeam
    public var bundleId: String
    public var version: String
    public var installedAt: Date
    public var expires: Date
    /// The Mac app installs it again before it ends, and when it is newer.
    public var keepsFresh = true
    /// Acorn was started on the phone from here, so iOS trusts it.
    public var opened = false

    public init(phone: ApplePhone, team: AppleTeam, bundleId: String, version: String, installedAt: Date, expires: Date, keepsFresh: Bool = true, opened: Bool = false) {
        self.phone = phone
        self.team = team
        self.bundleId = bundleId
        self.version = version
        self.installedAt = installedAt
        self.expires = expires
        self.keepsFresh = keepsFresh
        self.opened = opened
    }

    /// Two days before the end, or in the last third of a shorter time.
    public func isDue(version latest: String, now: Date = .now) -> Bool {
        let life = expires.timeIntervalSince(installedAt)
        return keepsFresh && (expires.timeIntervalSince(now) < min(2 * 86_400, life / 3) || AcornRelease.isNewer(latest, than: version))
    }
}

/// Puts Acorn on the user's own iPhone, signed with their own Apple account.
///
/// iOS starts an app only with a signature that Apple made for this phone.
/// Without the App Store the one official way to it is Xcode. So an empty app
/// with Acorn's ids is built with it ("Stub"): Xcode then registers the phone
/// and the ids and fetches the profiles. The finished iPhone app, which comes
/// with the Mac app, is signed again with them and installed. Nobody has to
/// build Acorn, and Acorn never sees the password of the Apple account.
public struct PhoneInstaller: Sendable {
    public enum Xcode: Hashable, Sendable {
        case missing
        /// It is there, but was never opened, or its licence is new.
        case needsOpening
        case ready(version: String)
    }

    public enum Step: Hashable, Sendable {
        case unpacking
        case profile(Int, of: Int)
        case signing
        case installing
    }

    public var log: URL
    public var workFolder: URL

    public init(log: URL? = nil, workFolder: URL? = nil) {
        let library = FileManager.default.urls(for: .libraryDirectory, in: .userDomainMask)[0]
        self.log = log ?? library.appendingPathComponent("Logs/Acorn/iphone-install.log")
        self.workFolder = workFolder ?? library.appendingPathComponent("Caches/app.acorn.mac/iphone", isDirectory: true)
    }

    // MARK: What is there

    /// Xcode's own folder of tools; `xcode-select` often names the small
    /// Command Line Tools instead, which cannot sign for a phone.
    static func developerFolder() -> String? {
        let fm = FileManager.default
        var apps = ["/Applications/Xcode.app", NSHomeDirectory() + "/Applications/Xcode.app"]
        if let link = try? fm.destinationOfSymbolicLink(atPath: "/var/db/xcode_select_link"), let r = link.range(of: "/Contents/Developer") {
            apps.insert(String(link[..<r.lowerBound]), at: 0)
        }
        apps += ((try? fm.contentsOfDirectory(atPath: "/Applications")) ?? []).filter { $0.hasPrefix("Xcode") && $0.hasSuffix(".app") }.sorted().reversed().map { "/Applications/" + $0 }
        return apps.map { $0 + "/Contents/Developer" }.first { fm.isExecutableFile(atPath: $0 + "/usr/bin/xcodebuild") }
    }

    public func xcode() async -> Xcode {
        guard Self.developerFolder() != nil else { return .missing }
        guard await run("/usr/bin/xcrun", ["xcodebuild", "-checkFirstLaunchStatus"], timeout: 60).ok else { return .needsOpening }
        let v = await run("/usr/bin/xcrun", ["xcodebuild", "-version"], timeout: 60)
        guard v.ok else { return .needsOpening }
        return .ready(version: v.output.split(whereSeparator: \.isNewline).first.map { $0.replacingOccurrences(of: "Xcode ", with: "") } ?? "")
    }

    /// The teams of the accounts in Xcode › Settings › Accounts. Free ones last:
    /// what a paid team signs works for a year.
    public func teams() -> [AppleTeam] {
        CFPreferencesAppSynchronize("com.apple.dt.Xcode" as CFString)
        return Self.teams(from: CFPreferencesCopyAppValue("IDEProvisioningTeamByIdentifier" as CFString, "com.apple.dt.Xcode" as CFString))
    }

    static func teams(from value: Any?) -> [AppleTeam] {
        var seen = Set<String>()
        return ((value as? [String: Any]) ?? [:]).sorted { $0.key < $1.key }.flatMap { ($0.value as? [[String: Any]]) ?? [] }.compactMap { t -> AppleTeam? in
            guard let id = t["teamID"] as? String, seen.insert(id).inserted else { return nil }
            let free = (t["isFreeProvisioningTeam"] as? NSNumber)?.boolValue ?? ((t["teamType"] as? String) == "Personal Team")
            return AppleTeam(id: id, name: t["teamName"] as? String ?? id, isFree: free)
        }
        .sorted { !$0.isFree && $1.isFree }
    }

    public func phones() async throws -> [ApplePhone] {
        let out = temporaryFile("devices.json")
        defer { try? FileManager.default.removeItem(at: out) }
        let r = await run("/usr/bin/xcrun", ["devicectl", "list", "devices", "--timeout", "10", "--json-output", out.path], timeout: 60)
        guard let data = try? Data(contentsOf: out) else {
            throw AcornError(code: "phone_list", message: String(localized: "The iPhones near this Mac could not be read."), hint: r.output.split(whereSeparator: \.isNewline).last.map(String.init))
        }
        return try Self.phones(from: data)
    }

    static func phones(from json: Data) throws -> [ApplePhone] {
        struct Answer: Decodable {
            struct Result: Decodable { var devices: [Device] }
            struct Device: Decodable {
                var identifier: String
                var hardwareProperties: Hardware?
                var deviceProperties: Properties?
                var connectionProperties: Connection?
            }
            struct Hardware: Decodable { var udid: String?; var platform: String?; var marketingName: String?; var productType: String?; var reality: String? }
            struct Properties: Decodable { var name: String?; var osVersionNumber: String?; var developerModeStatus: String? }
            struct Connection: Decodable { var pairingState: String?; var tunnelState: String? }
            var result: Result
        }
        return try JSONDecoder().decode(Answer.self, from: json).result.devices.compactMap { d in
            guard let h = d.hardwareProperties, let udid = h.udid, ["iOS", "iPadOS"].contains(h.platform ?? ""), h.reality ?? "physical" == "physical" else { return nil }
            let paired = d.connectionProperties?.pairingState == "paired"
            return ApplePhone(id: d.identifier, udid: udid, name: d.deviceProperties?.name ?? h.marketingName ?? "iPhone", model: h.marketingName ?? h.productType ?? "iPhone",
                              system: d.deviceProperties?.osVersionNumber ?? "", developerMode: d.deviceProperties?.developerModeStatus == "enabled",
                              paired: paired, reachable: paired && d.connectionProperties?.tunnelState != "unavailable")
        }
        .sorted { ($0.reachable ? 0 : 1, $0.name) < ($1.reachable ? 0 : 1, $1.name) }
    }

    // MARK: Install

    /// - Parameter fresh: ask Apple for new profiles, to put the end off.
    public func install(app ipa: URL, on phone: ApplePhone, team: AppleTeam, fresh: Bool, progress: @escaping @Sendable (Step) -> Void) async throws -> PhoneInstall {
        let fm = FileManager.default
        startLog()
        progress(.unpacking)
        try? fm.removeItem(at: workFolder)
        try fm.createDirectory(at: workFolder, withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: workFolder) }

        let unpacked = workFolder.appendingPathComponent("app", isDirectory: true)
        let unzip = await run("/usr/bin/ditto", ["-x", "-k", ipa.path, unpacked.path], timeout: 120)
        guard unzip.ok, let app = Self.contents(unpacked.appendingPathComponent("Payload")).first(where: { $0.pathExtension == "app" }) else {
            throw AcornError(code: "phone_app_file", message: String(localized: "The iPhone app in this copy of Acorn is damaged."), hint: String(localized: "Download Acorn for the Mac again."))
        }
        let extensions = Self.contents(app.appendingPathComponent("PlugIns")).filter { $0.pathExtension == "appex" }
        let ids = Ids(team: team.id)
        let original = try Self.info(app)["CFBundleIdentifier"] as? String ?? ""
        let version = try Self.info(app)["CFBundleShortVersionString"] as? String ?? "0"
        var parts: [(bundle: URL, id: String)] = [(app, ids.app)]
        for e in extensions {
            let id = try Self.info(e)["CFBundleIdentifier"] as? String ?? ""
            guard id.hasPrefix(original + ".") else { continue }
            parts.append((e, ids.app + id.dropFirst(original.count)))
        }

        // One empty app per id: Xcode fetches a profile for each.
        if fresh { forgetProfiles(of: parts.map(\.id), team: team.id) }
        let project = workFolder.appendingPathComponent("Stub.xcodeproj", isDirectory: true)
        try fm.createDirectory(at: project, withIntermediateDirectories: true)
        try "int main(void) { return 0; }\n".write(to: workFolder.appendingPathComponent("main.c"), atomically: true, encoding: .utf8)
        var expires = Date.distantFuture
        var identity = ""
        for (i, part) in parts.enumerated() {
            progress(.profile(i + 1, of: parts.count))
            let stub = try await buildStub(id: part.id, isApp: i == 0, ids: ids, team: team, phone: phone)
            let profile = stub.appendingPathComponent("embedded.mobileprovision")
            guard fm.fileExists(atPath: profile.path) else {
                throw AcornError(code: "phone_signing", message: String(localized: "Xcode made no signature for this iPhone."), hint: Self.logHint)
            }
            expires = min(expires, try await expiry(of: profile))
            if identity.isEmpty { identity = try await signer(of: stub) }
            // Its right to the shared folder and the keychain, as Apple allowed it.
            let rights = workFolder.appendingPathComponent("rights-\(i).plist")
            guard await run("/usr/bin/codesign", ["-d", "--entitlements", rights.path, "--xml", stub.path], timeout: 60).ok else {
                throw AcornError(code: "phone_signing", message: String(localized: "The signature from Xcode could not be read."), hint: Self.logHint)
            }
            let to = part.bundle.appendingPathComponent("embedded.mobileprovision")
            try? fm.removeItem(at: to)
            try fm.copyItem(at: profile, to: to)
            try Self.patch(part.bundle, id: part.id, ids: ids, rights: rights)
        }

        progress(.signing)
        for bundle in parts.map(\.bundle) {
            for f in Self.contents(bundle.appendingPathComponent("Frameworks")) where ["framework", "dylib"].contains(f.pathExtension) {
                try await sign(f, identity: identity, rights: nil)
            }
        }
        for i in parts.indices.reversed() { // the app last: its signature covers the rest
            try await sign(parts[i].bundle, identity: identity, rights: workFolder.appendingPathComponent("rights-\(i).plist"))
        }

        progress(.installing)
        var installed = CommandResult(status: 1, output: "")
        for attempt in 1...3 { // the phone sometimes refuses the first connection
            installed = await run("/usr/bin/xcrun", ["devicectl", "device", "install", "app", "--device", phone.id, app.path], timeout: 300)
            if installed.ok || !Self.isConnectionTrouble(installed.output) || attempt == 3 { break }
            try await Task.sleep(for: .seconds(5))
        }
        guard installed.ok else { throw Self.explain(installed.output, phone: phone) }
        return PhoneInstall(phone: phone, team: team, bundleId: ids.app, version: version, installedAt: .now, expires: expires)
    }

    /// Starts Acorn on the phone, with a link when there is one (pairing).
    public func open(_ install: PhoneInstall, link: URL?) async throws {
        var args = ["devicectl", "device", "process", "launch", "--terminate-existing", "--device", install.phone.id]
        if let link { args += ["--payload-url", link.absoluteString] }
        let r = await run("/usr/bin/xcrun", args + [install.bundleId], timeout: 90, secret: link?.absoluteString)
        guard r.ok else { throw Self.explain(r.output, phone: install.phone) }
    }

    // MARK: Parts

    /// Ids of the user's own: `app.acorn.ios` belongs to one Apple account.
    struct Ids {
        var app: String, group: String
        init(team: String) {
            app = "app.acorn." + team.lowercased()
            group = "group." + app
        }
        static let keychain = "app.acorn.shared"
    }

    private func buildStub(id: String, isApp: Bool, ids: Ids, team: AppleTeam, phone: ApplePhone) async throws -> URL {
        let wanted = workFolder.appendingPathComponent("wanted.plist")
        let prefix = "$(AppIdentifierPrefix)"
        let rights: [String: Any] = ["com.apple.security.application-groups": [ids.group],
                                     "keychain-access-groups": (isApp ? [prefix + id] : []) + [prefix + Ids.keychain]]
        try PropertyListSerialization.data(fromPropertyList: rights, format: .xml, options: 0).write(to: wanted)
        // The settings stand in the project file. As arguments of xcodebuild,
        // Xcode makes the app id but leaves its shared folder out.
        let project = workFolder.appendingPathComponent("Stub.xcodeproj", isDirectory: true)
        try Self.stubProject(id: id, team: team.id).write(to: project.appendingPathComponent("project.pbxproj"), atomically: true, encoding: .utf8)
        let products = workFolder.appendingPathComponent("build", isDirectory: true)
        func build(_ destination: String) async -> CommandResult {
            try? FileManager.default.removeItem(at: products)
            return await run("/usr/bin/xcrun", ["xcodebuild", "-project", project.path, "-scheme", "Stub", "-configuration", "Release",
                                                "-destination", destination, "-destination-timeout", "20", "-derivedDataPath", products.path,
                                                "-allowProvisioningUpdates", "-allowProvisioningDeviceRegistration", "build"], timeout: 300)
        }
        // With the phone as the target Xcode registers it with the account.
        var r = await build("id=\(phone.udid)")
        if !r.ok, r.output.contains("Unable to find a destination") || r.output.contains("Timed out waiting for all destinations") {
            r = await build("generic/platform=iOS")
        }
        guard r.ok else { throw Self.explain(r.output, phone: phone) }
        return products.appendingPathComponent("Build/Products/Release-iphoneos/Stub.app", isDirectory: true)
    }

    private func sign(_ item: URL, identity: String, rights: URL?) async throws {
        let r = await run("/usr/bin/codesign", ["--force", "--sign", identity, "--timestamp=none", "--generate-entitlement-der"] + (rights.map { ["--entitlements", $0.path] } ?? []) + [item.path], timeout: 120)
        guard r.ok else { throw Self.explain(r.output, phone: nil) }
    }

    /// The certificate that signed the stub, as codesign names it.
    private func signer(of stub: URL) async throws -> String {
        let prefix = workFolder.appendingPathComponent("signer").path
        _ = await run("/usr/bin/codesign", ["-d", "--extract-certificates=\(prefix)", stub.path], timeout: 60)
        guard let der = try? Data(contentsOf: URL(fileURLWithPath: prefix + "0")) else {
            throw AcornError(code: "phone_signing", message: String(localized: "The signature from Xcode could not be read."), hint: Self.logHint)
        }
        return Insecure.SHA1.hash(data: der).map { String(format: "%02X", $0) }.joined()
    }

    private func expiry(of profile: URL) async throws -> Date {
        let plain = workFolder.appendingPathComponent("profile.plist")
        let r = await run("/usr/bin/security", ["cms", "-D", "-i", profile.path, "-o", plain.path], timeout: 60)
        guard r.ok, let date = Self.profile(plain)?["ExpirationDate"] as? Date else {
            throw AcornError(code: "phone_signing", message: String(localized: "The profile from Apple could not be read."), hint: Self.logHint)
        }
        return date
    }

    static func profile(_ file: URL) -> [String: Any]? {
        (try? Data(contentsOf: file)).flatMap { try? PropertyListSerialization.propertyList(from: $0, format: nil) as? [String: Any] }
    }

    /// Xcode uses a profile until it ends. To get a new one, the old file of
    /// our own ids must go. Others stay as they are.
    private func forgetProfiles(of ids: [String], team: String) {
        let folder = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Developer/Xcode/UserData/Provisioning Profiles", isDirectory: true)
        let mine = Set(ids.map { team + "." + $0 })
        for f in Self.contents(folder) where f.pathExtension == "mobileprovision" {
            guard let data = try? Data(contentsOf: f), let start = data.range(of: Data("<?xml".utf8)), let end = data.range(of: Data("</plist>".utf8)),
                  let plist = try? PropertyListSerialization.propertyList(from: data[start.lowerBound..<end.upperBound], format: nil) as? [String: Any],
                  let id = (plist["Entitlements"] as? [String: Any])?["application-identifier"] as? String, mine.contains(id) else { continue }
            try? FileManager.default.removeItem(at: f)
        }
    }

    private static func info(_ bundle: URL) throws -> [String: Any] {
        let data = try Data(contentsOf: bundle.appendingPathComponent("Info.plist"))
        return try PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any] ?? [:]
    }

    /// Gives a bundle its new id, and the names of the shared folder and
    /// keychain it finds its data by.
    static func patch(_ bundle: URL, id: String, ids: Ids, rights: URL) throws {
        var info = try info(bundle)
        info["CFBundleIdentifier"] = id
        info["AcornAppGroup"] = ids.group
        let groups = profile(rights)?["keychain-access-groups"] as? [String] ?? []
        info["AcornKeychainGroup"] = groups.first { $0.hasSuffix("." + Ids.keychain) } ?? ""
        try PropertyListSerialization.data(fromPropertyList: info, format: .binary, options: 0).write(to: bundle.appendingPathComponent("Info.plist"))
    }

    private static func contents(_ folder: URL) -> [URL] {
        (try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)) ?? []
    }

    // MARK: What went wrong

    static let logHint = String(localized: "The details are in ~/Library/Logs/Acorn/iphone-install.log.")

    static func isConnectionTrouble(_ output: String) -> Bool {
        ["timed out", "connection was", "not connected", "Unable to locate", "could not be found", "tunnel"].contains { output.localizedCaseInsensitiveContains($0) }  // stays English
    }

    /// Turns what Apple's tools say into what the user can do.
    static func explain(_ output: String, phone: ApplePhone?) -> AcornError {
        func has(_ words: String...) -> Bool { words.contains { output.localizedCaseInsensitiveContains($0) } }
        let name = phone?.name ?? String(localized: "the iPhone")
        if has("explicitly trusted", "has not been trusted") {
            return AcornError(code: "phone_not_trusted", message: String(localized: "\(name) does not trust your Apple account yet."),
                              hint: String(localized: "On the iPhone: Settings › General › VPN & Device Management › your Apple account › Trust. The iPhone needs the internet for it."))
        }
        if has("Developer Mode disabled", "developer mode is not enabled", "Developer Mode is disabled") {
            return AcornError(code: "phone_developer_mode", message: String(localized: "Developer Mode is off on \(name)."),
                              hint: String(localized: "On the iPhone: Settings › Privacy & Security › Developer Mode. The iPhone restarts once."))
        }
        if has("was not, or could not be, unlocked", "device is locked", "passcode protected", "kAMDMobileImageMounterDeviceLocked") {
            return AcornError(code: "phone_locked", message: String(localized: "\(name) is locked."), hint: String(localized: "Unlock it and try again."))
        }
        if has("maximum number of installed apps", "0xe8008021", "maximum number of apps for free") {
            return AcornError(code: "phone_app_limit", message: String(localized: "\(name) has three apps from free Apple accounts already."), hint: String(localized: "Apple allows no more. Delete one of them and try again."))
        }
        if has("maximum App ID limit", "maximum number of App IDs") {
            return AcornError(code: "phone_id_limit", message: String(localized: "Your Apple account made too many app ids this week."), hint: String(localized: "A free account may make 10 in 7 days. Try again in some days."))
        }
        if has("No Accounts", "No Account for Team", "Unable to log in", "session has expired", "Your session", "missing Xcode-Token") {
            return AcornError(code: "phone_account", message: String(localized: "Xcode is not signed in to your Apple account."), hint: String(localized: "In Xcode: Settings › Accounts, sign in, and try again."))
        }
        if has("PLA Update available", "agreement has been updated", "accept the latest", "license agreement") {
            return AcornError(code: "phone_agreement", message: String(localized: "Apple waits for you to accept its agreement."), hint: String(localized: "Sign in at developer.apple.com/account and accept it, then try again."))
        }
        if has("is not installed. Please download", "is not installed. To use with Xcode", "platform is not installed", "iOS platform not installed") {
            return AcornError(code: "phone_platform", message: String(localized: "Xcode does not have its iOS part yet."), hint: String(localized: "In Xcode: Settings › Components, get iOS, and try again."))
        }
        if has("errSecInternalComponent", "User interaction is not allowed", "errSecAuthFailed") {
            return AcornError(code: "phone_keychain", message: String(localized: "The keychain did not let Acorn use your signing certificate."), hint: String(localized: "Try again. When macOS asks whether codesign may use the key, choose Always Allow."))
        }
        if has("The Internet connection appears to be offline", "A server with the specified hostname could not be found", "NSURLErrorDomain") {
            return AcornError(code: "network_offline", message: String(localized: "Apple's signing service cannot be reached."), hint: String(localized: "Check the internet connection of this Mac and try again."))
        }
        if phone != nil, isConnectionTrouble(output) {
            return AcornError(code: "phone_unreachable", message: String(localized: "\(name) cannot be reached."), hint: String(localized: "Unlock it, and connect it with a cable or bring it into the same Wi-Fi. Then try again."))
        }
        let line = output.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.first { $0.localizedCaseInsensitiveContains("error:") }
        let why = line.map { l in l.range(of: "error:", options: .caseInsensitive).map { String(l[$0.upperBound...]).trimmingCharacters(in: .whitespaces) } ?? l }
        return AcornError(code: "phone_install", message: why.map { String(localized: "Apple's tools say:") + " " + $0.prefix(300) } ?? String(localized: "Acorn could not be put on the iPhone."), hint: logHint)
    }

    // MARK: Commands

    struct CommandResult: Sendable {
        var status: Int32
        var output: String
        var ok: Bool { status == 0 }
    }

    private func startLog() {
        try? FileManager.default.createDirectory(at: log.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? Data().write(to: log)
    }

    private func note(_ text: String) {
        guard let h = try? FileHandle(forWritingTo: log) else { return }
        defer { try? h.close() }
        _ = try? h.seekToEnd()
        try? h.write(contentsOf: Data(text.utf8))
    }

    private func temporaryFile(_ name: String) -> URL {
        FileManager.default.temporaryDirectory.appendingPathComponent("acorn-\(UUID().uuidString)-\(name)")
    }

    /// Runs a tool and collects what it says, with a time limit.
    /// `secret` does not get into the log.
    func run(_ tool: String, _ args: [String], timeout: TimeInterval, secret: String? = nil) async -> CommandResult {
        let result = await withCheckedContinuation { (done: CheckedContinuation<CommandResult, Never>) in
            DispatchQueue.global(qos: .userInitiated).async {
                let p = Process()
                p.executableURL = URL(fileURLWithPath: tool)
                p.arguments = args
                var env = ProcessInfo.processInfo.environment
                if let dev = Self.developerFolder() { env["DEVELOPER_DIR"] = dev }
                env["LC_ALL"] = "en_US.UTF-8"
                p.environment = env
                p.standardInput = FileHandle.nullDevice
                let pipe = Pipe()
                p.standardOutput = pipe
                p.standardError = pipe
                do { try p.run() } catch {
                    done.resume(returning: CommandResult(status: 127, output: error.localizedDescription))
                    return
                }
                let clock = DispatchWorkItem { if p.isRunning { p.terminate() } }
                DispatchQueue.global().asyncAfter(deadline: .now() + timeout, execute: clock)
                let data = pipe.fileHandleForReading.readDataToEndOfFile()
                p.waitUntilExit()
                clock.cancel()
                var text = String(decoding: data, as: UTF8.self)
                if p.terminationReason == .uncaughtSignal { text += "\nerror: timed out" }
                done.resume(returning: CommandResult(status: p.terminationReason == .uncaughtSignal ? 124 : p.terminationStatus, output: text))
            }
        }
        var line = "$ " + ([tool] + args).joined(separator: " ") + "\n" + result.output + "\n[\(result.status)]\n\n"
        if let secret { line = line.replacingOccurrences(of: secret, with: "…") }
        note(line)
        return result
    }

    /// The smallest Xcode project that makes an iPhone app. The rights come from
    /// a file next to it.
    static func stubProject(id bundleId: String, team: String) -> String {
        func id(_ n: Int) -> String { String(format: "AC0E1000000000000000%04X", n) }
        let base = "SDKROOT = iphoneos; IPHONEOS_DEPLOYMENT_TARGET = 26.0; GENERATE_INFOPLIST_FILE = YES; PRODUCT_NAME = Stub; CODE_SIGN_STYLE = Automatic; "
            + "CODE_SIGN_IDENTITY = \"Apple Development\"; MARKETING_VERSION = 1.0; CURRENT_PROJECT_VERSION = 1; TARGETED_DEVICE_FAMILY = \"1,2\"; ARCHS = arm64; ENABLE_DEBUG_DYLIB = NO;"
            + " PRODUCT_BUNDLE_IDENTIFIER = \"\(bundleId)\"; DEVELOPMENT_TEAM = \"\(team)\"; CODE_SIGN_ENTITLEMENTS = wanted.plist;"
        return """
        // !$*UTF8*$!
        {
        archiveVersion = 1; classes = {}; objectVersion = 56;
        objects = {
        \(id(1)) = {isa = PBXBuildFile; fileRef = \(id(2)); };
        \(id(2)) = {isa = PBXFileReference; lastKnownFileType = sourcecode.c.c; path = main.c; sourceTree = "<group>"; };
        \(id(3)) = {isa = PBXFileReference; explicitFileType = wrapper.application; includeInIndex = 0; path = Stub.app; sourceTree = BUILT_PRODUCTS_DIR; };
        \(id(4)) = {isa = PBXGroup; children = (\(id(2)), \(id(5)), ); sourceTree = "<group>"; };
        \(id(5)) = {isa = PBXGroup; children = (\(id(3)), ); name = Products; sourceTree = "<group>"; };
        \(id(6)) = {isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = (\(id(1)), ); runOnlyForDeploymentPostprocessing = 0; };
        \(id(7)) = {isa = PBXNativeTarget; buildConfigurationList = \(id(8)); buildPhases = (\(id(6)), ); buildRules = (); dependencies = (); name = Stub; productName = Stub; productReference = \(id(3)); productType = "com.apple.product-type.application"; };
        \(id(8)) = {isa = XCConfigurationList; buildConfigurations = (\(id(9)), ); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release; };
        \(id(9)) = {isa = XCBuildConfiguration; buildSettings = {\(base) }; name = Release; };
        \(id(10)) = {isa = XCConfigurationList; buildConfigurations = (\(id(11)), ); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release; };
        \(id(11)) = {isa = XCBuildConfiguration; buildSettings = {}; name = Release; };
        \(id(12)) = {isa = PBXProject; attributes = {}; buildConfigurationList = \(id(10)); compatibilityVersion = "Xcode 14.0"; developmentRegion = en; hasScannedForEncodings = 0; knownRegions = (en, Base, ); mainGroup = \(id(4)); productRefGroup = \(id(5)); projectDirPath = ""; projectRoot = ""; targets = (\(id(7)), ); };
        };
        rootObject = \(id(12));
        }
        """
    }
}
#endif
