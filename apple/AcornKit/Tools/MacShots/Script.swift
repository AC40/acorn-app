import AcornKit
import Foundation

/// Something that did not go as the script says.
struct Problem: Error, CustomStringConvertible {
    var description: String
    init(_ s: String) { description = s }
}

typealias Step = @MainActor () async throws -> Void

/// One command of the script: `{"<name>":<value>}`, with options beside it.
@MainActor struct Command {
    let name: String
    let options: [String]
    let help: String
    /// Reads the value and the options, before anything runs.
    let parse: @MainActor (Fields) throws -> Step

    init(_ name: String, options: [String] = [], _ help: String, parse: @escaping @MainActor (Fields) throws -> Step) {
        (self.name, self.options, self.help, self.parse) = (name, options, help, parse)
    }

    /// `{"<name>":true}` or false.
    static func toggle(_ name: String, _ help: String, _ set: @escaping @MainActor (Bool) async throws -> Void) -> Command {
        Command(name, help) { f in
            let on = try f.flag()
            return { try await set(on) }
        }
    }

    /// `{"<name>":true}`.
    static func plain(_ name: String, _ help: String, _ run: @escaping Step) -> Command {
        Command(name, help) { f in
            guard try f.flag() else { throw Problem("\"\(name)\" takes only true") }
            return run
        }
    }

    static let all = navigation + input + windows + content + system

    static var list: String {
        all.map { c in
            let head = "  \"\(c.name)\"" + (c.options.isEmpty ? "" : "  with " + c.options.map { "\"\($0)\"" }.joined(separator: ", "))
            return head + "\n" + c.help.split(separator: "\n").map { "      " + $0 }.joined(separator: "\n")
        }.joined(separator: "\n")
    }
}

/// The values of one line, as one of its commands reads them.
struct Fields {
    let name: String
    let values: [String: JSONValue]

    private func read<T>(_ key: String, _ kind: String, _ take: (JSONValue) -> T?) throws -> T? {
        guard let v = values[key] else { return nil }
        guard let t = take(v) else { throw Problem("\"\(key)\" needs \(kind), not \(v.compactJSON)") }
        return t
    }

    private func own<T>(_ kind: String, _ take: (JSONValue) -> T?) throws -> T {
        guard let t = try read(name, kind, take) else { throw Problem("\"\(name)\" has no value") }
        return t
    }

    func text(_ key: String) throws -> String? { try read(key, "a text", \.stringValue) }
    func flag(_ key: String) throws -> Bool? { try read(key, "true or false", \.boolValue) }
    func number(_ key: String) throws -> Double? { try read(key, "a number", \.doubleValue) }
    func whole(_ key: String) throws -> Int? { try read(key, "a whole number", Self.whole) }
    func texts(_ key: String) throws -> [String]? { try read(key, "a list of texts", Self.texts) }

    func text() throws -> String { try own("a text", \.stringValue) }
    func flag() throws -> Bool { try own("true or false", \.boolValue) }
    func number() throws -> Double { try own("a number", \.doubleValue) }
    func whole() throws -> Int { try own("a whole number", Self.whole) }
    func texts() throws -> [String] { try own("a list of texts", Self.texts) }
    func object() throws -> [String: JSONValue] { try own("an object", \.objectValue) }
    func numbers(_ count: Int) throws -> [Double] {
        try own("\(count) numbers") { v in Self.each(v, \.doubleValue).flatMap { $0.count == count ? $0 : nil } }
    }
    func point() throws -> CGPoint {
        let p = try numbers(2)
        return CGPoint(x: p[0], y: p[1])
    }

    func one<E: RawRepresentable<String> & CaseIterable>(of type: E.Type = E.self) throws -> E {
        try own(Self.names(E.self), Self.one)
    }
    func one<E: RawRepresentable<String> & CaseIterable>(_ key: String, of type: E.Type = E.self) throws -> E? {
        try read(key, Self.names(E.self), Self.one)
    }

    /// The commands that take a window read it from "window".
    func window() throws -> WindowName { try one("window") ?? .main }

    /// The value as fields of their own, of which only these are allowed.
    func inside(_ allowed: [String]) throws -> Fields {
        let given = try object()
        if let odd = given.keys.first(where: { !allowed.contains($0) }) { throw Problem("\"\(name)\" does not know \"\(odd)\"") }
        return Fields(name: name, values: given)
    }

    private static func whole(_ v: JSONValue) -> Int? { v.doubleValue.flatMap(Int.init(exactly:)) }
    private static func texts(_ v: JSONValue) -> [String]? { each(v, \.stringValue) }
    private static func each<T>(_ v: JSONValue, _ take: (JSONValue) -> T?) -> [T]? {
        guard let all = v.arrayValue else { return nil }
        let good = all.compactMap(take)
        return good.count == all.count ? good : nil
    }
    private static func names<E: RawRepresentable<String> & CaseIterable>(_: E.Type) -> String {
        "one of " + E.allCases.map { "\"\($0.rawValue)\"" }.joined(separator: ", ")
    }
    private static func one<E: RawRepresentable<String> & CaseIterable>(_ v: JSONValue) -> E? { v.stringValue.flatMap(E.init(rawValue:)) }
}

/// A script, read as a whole before its first command runs: a picture of the
/// wrong state is worse than none.
@MainActor struct Script {
    private var lines: [(number: Int, steps: [Step])] = []

    init(_ text: String) throws {
        let known = Dictionary(uniqueKeysWithValues: Command.all.map { ($0.name, $0) })
        var wrong: [String] = []
        for (i, line) in text.components(separatedBy: "\n").enumerated() where !line.trimmingCharacters(in: .whitespaces).isEmpty && !line.hasPrefix("#") {
            do {
                let values: [String: JSONValue]
                do { values = try JSONDecoder().decode([String: JSONValue].self, from: Data(line.utf8)) } catch { throw Problem("not a JSON object: \(line)") }
                // "page" is a command, and beside "botSettings" an option of it.
                let options = Set(values.keys.flatMap { known[$0]?.options ?? [] })
                let steps = try values.keys.filter { !options.contains($0) }.sorted { Self.place(of: $0, in: line) < Self.place(of: $1, in: line) }.map { key in
                    guard let c = known[key] else { throw Problem("no command \"\(key)\"") }
                    return try c.parse(Fields(name: key, values: values))
                }
                lines.append((i + 1, steps))
            } catch { wrong.append("line \(i + 1): \(error)") }
        }
        if !wrong.isEmpty { throw Problem(wrong.joined(separator: "\n")) }
    }

    /// The commands of a line run in the order they are written, which a dictionary loses.
    private static func place(of key: String, in line: String) -> String.Index {
        line.range(of: #"(?<!\\)"\#(NSRegularExpression.escapedPattern(for: key))"\s*:"#, options: .regularExpression)?.lowerBound ?? line.endIndex
    }

    /// Runs every line. A step that fails ends its line, and the run goes on:
    /// the other pictures are still of use.
    func run() async {
        for line in lines {
            do { for step in line.steps { try await step() } } catch { Shots.failed("line \(line.number): \(error)") }
        }
    }
}
