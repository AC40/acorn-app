// Runs the iPhone installer of the Mac app without the app, for real-run
// checks and for a look at what Apple's tools say.
//
//   swift run PhoneCheck status
//   swift run PhoneCheck install Acorn-iOS.ipa [--fresh]
//   swift run PhoneCheck open [acorn://…]
import AcornKit
import Foundation

let installer = PhoneInstaller()
let memory = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-phonecheck.json")
let args = Array(CommandLine.arguments.dropFirst())
do {
    let phones = try await installer.phones()
    switch args.first {
    case "install":
        guard let phone = phones.first(where: \.reachable), let team = installer.teams().first else { print("no phone or no team"); exit(1) }
        let i = try await installer.install(app: URL(fileURLWithPath: args[1]), on: phone, team: team, fresh: args.contains("--fresh")) { print("step", $0) }
        try JSONEncoder().encode(i).write(to: memory)
        print("installed", i.version, i.bundleId, "until", i.expires)
    case "open":
        let i = try JSONDecoder().decode(PhoneInstall.self, from: Data(contentsOf: memory))
        try await installer.open(i, link: args.count > 1 ? URL(string: args[1]) : nil)
        print("opened")
    default:
        print("xcode", await installer.xcode())
        print("teams", installer.teams().map { "\($0.id) free=\($0.isFree)" })
        for p in phones { print("phone", p.model, p.system, "developer mode", p.developerMode, "reachable", p.reachable) }
    }
} catch let e as AcornError { print("error \(e.code): \(e.message) \(e.hint ?? "")"); exit(1) }
