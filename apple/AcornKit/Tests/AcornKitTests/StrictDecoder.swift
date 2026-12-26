import Foundation
@testable import AcornKit

/// Decodes JSON with the real types of the app and writes down what they
/// quietly pass over: words that an enum does not know, required fields that
/// are missing, values that `try?` or `@Lenient` threw away, and fields that
/// nothing reads.
final class StrictReport {
    /// What is wrong: "GET /api/bots: Bot.status: …".
    var problems: [String] = []
    /// Fields in the JSON that a type does not read: "Bot.voice".
    var ignored: Set<String> = []
    /// Fields that a type reads, and those of them that were in the JSON.
    var asked: Set<String> = [], found: Set<String> = []
    var source = ""

    func read<T: Decodable>(_ type: T.Type, _ value: JSONValue, from source: String) -> T? {
        self.source = source
        return try? unbox(type, value, at: name(type))
    }

    fileprivate func problem(_ place: String, _ text: String) { problems.append("\(source): \(place): \(text)") }

    fileprivate func name(_ type: Any.Type) -> String { String(reflecting: type).replacingOccurrences(of: "AcornKit.", with: "") }

    fileprivate func unbox<T: Decodable>(_ type: T.Type, _ value: JSONValue, at place: String) throws -> T {
        if type == JSONValue.self { return value as! T }
        let before = problems.count
        do {
            if let plain = try plain(type, value) { return plain }
            let owner = name(type), keys = Keys()
            let result = try T(from: StrictDecoder(value: value, report: self, owner: owner, keys: keys))
            for k in keys.present.subtracting(keys.asked) { ignored.insert("\(owner).\(k)") }
            for k in keys.asked { asked.insert("\(owner).\(k)") }
            for k in keys.asked.intersection(keys.present) { found.insert("\(owner).\(k)") }
            // The samples hold "Some text" where the server has no list of words.
            if let word = result as? any OpenEnum, case .string(let raw) = value, word.rawValue != raw, raw != "Some text" {
                problem(place, "\(owner) does not know \"\(raw)\"")
            }
            if let item = result as? Item { try data(of: item) }
            return result
        } catch {
            // The innermost place says it; those around it only pass it on.
            if problems.count == before { problem(place, "\(error)") }
            throw error
        }
    }

    /// `Item.payload` swallows errors, so the data is read once more here.
    private func data(of item: Item) throws {
        guard let d = item.data else { return }
        let place = "Item.data of \(item.kind.rawValue)"
        switch item.kind {
        case .userMessage: _ = try unbox(UserMessageData.self, d, at: place)
        case .toolCall: _ = try unbox(ToolCallData.self, d, at: place)
        case .approval: _ = try unbox(ApprovalRequest.self, d, at: place)
        case .plan: _ = try unbox(PlanData.self, d, at: place)
        case .botMessage: _ = try unbox(BotMessageData.self, d, at: place)
        case .routineRun: _ = try unbox(RoutineRunData.self, d, at: place)
        case .handoff: _ = try unbox(HandoffData.self, d, at: place)
        case .compaction: _ = try unbox(CompactionData.self, d, at: place)
        case .system: _ = try unbox(SystemData.self, d, at: place)
        case .error: _ = try unbox(ErrorData.self, d, at: place)
        case .turnSummary: _ = try unbox(TurnSummaryData.self, d, at: place)
        case .files: _ = try unbox(FilesData.self, d, at: place)
        case .page: _ = try unbox(PageCardData.self, d, at: place)
        case .signIn: _ = try unbox(SignInCardData.self, d, at: place)
        case .routineNotice: _ = try unbox(RoutineNoticeData.self, d, at: place)
        case .routineSuggestion: _ = try unbox(RoutineSuggestionData.self, d, at: place)
        case .tasks: _ = try unbox(TasksCardData.self, d, at: place)
        case .taskResults: _ = try unbox(TaskResultsData.self, d, at: place)
        case .meeting: _ = try unbox(MeetingCardData.self, d, at: place)
        case .assistantMessage, .thinking, .unknown: break
        }
    }

    /// The types that JSONDecoder reads by itself; nil for all others.
    private func plain<T>(_ type: T.Type, _ value: JSONValue) throws -> T? {
        func wrong() -> DecodingError { .typeMismatch(type, .init(codingPath: [], debugDescription: "\(value.kind) instead of \(name(type))")) }
        switch type {
        case is Bool.Type:
            guard case .bool(let b) = value else { throw wrong() }
            return b as? T
        case is String.Type:
            guard case .string(let s) = value else { throw wrong() }
            return s as? T
        case is Double.Type:
            guard case .number(let n) = value else { throw wrong() }
            return n as? T
        case is Int.Type:
            guard case .number(let n) = value, let i = Int(exactly: n) else { throw wrong() }
            return i as? T
        case is Int64.Type:
            guard case .number(let n) = value, let i = Int64(exactly: n) else { throw wrong() }
            return i as? T
        case is Date.Type:
            guard case .string(let s) = value, let d = RFC3339.parse(s) else { throw wrong() }
            return d as? T
        case is Data.Type:
            guard case .string(let s) = value, let d = Data(base64Encoded: s) else { throw wrong() }
            return d as? T
        case is URL.Type:
            guard case .string(let s) = value, let u = URL(string: s) else { throw wrong() }
            return u as? T
        default: return nil
        }
    }
}

private extension JSONValue {
    var kind: String {
        switch self {
        case .null: "null"
        case .bool: "a bool"
        case .number: "a number"
        case .string: "a string"
        case .array: "a list"
        case .object: "an object"
        }
    }
}

private final class Keys {
    var present: Set<String> = [], asked: Set<String> = []
}

private struct StrictDecoder: Decoder {
    let value: JSONValue
    let report: StrictReport
    let owner: String
    let keys: Keys
    var codingPath: [any CodingKey] { [] }
    var userInfo: [CodingUserInfoKey: Any] { [:] }

    func container<Key: CodingKey>(keyedBy type: Key.Type) throws -> KeyedDecodingContainer<Key> {
        guard case .object(let o) = value else { throw DecodingError.typeMismatch([String: Any].self, .init(codingPath: [], debugDescription: "\(value.kind) instead of an object")) }
        keys.present.formUnion(o.keys)
        return KeyedDecodingContainer(Fields<Key>(object: o, decoder: self))
    }

    func unkeyedContainer() throws -> any UnkeyedDecodingContainer {
        guard case .array(let a) = value else { throw DecodingError.typeMismatch([Any].self, .init(codingPath: [], debugDescription: "\(value.kind) instead of a list")) }
        return Elements(list: a, decoder: self)
    }

    func singleValueContainer() throws -> any SingleValueDecodingContainer { One(decoder: self) }
}

private struct Fields<Key: CodingKey>: KeyedDecodingContainerProtocol {
    let object: [String: JSONValue]
    let decoder: StrictDecoder
    var codingPath: [any CodingKey] { [] }
    var allKeys: [Key] {
        decoder.keys.asked.formUnion(object.keys)
        return object.keys.sorted().compactMap(Key.init(stringValue:))
    }

    func contains(_ key: Key) -> Bool {
        decoder.keys.asked.insert(key.stringValue)
        return object[key.stringValue] != nil
    }
    func decodeNil(forKey key: Key) throws -> Bool { contains(key) ? object[key.stringValue] == .null : true }
    func decode<T: Decodable>(_ type: T.Type, forKey key: Key) throws -> T {
        let place = "\(decoder.owner).\(key.stringValue)"
        guard contains(key), let v = object[key.stringValue] else {
            decoder.report.problem(place, "is missing")
            throw DecodingError.keyNotFound(key, .init(codingPath: [], debugDescription: place))
        }
        return try decoder.report.unbox(type, v, at: place)
    }
    func nestedContainer<N: CodingKey>(keyedBy type: N.Type, forKey key: Key) throws -> KeyedDecodingContainer<N> { try inner(key).container(keyedBy: type) }
    func nestedUnkeyedContainer(forKey key: Key) throws -> any UnkeyedDecodingContainer { try inner(key).unkeyedContainer() }
    func superDecoder() throws -> any Decoder { decoder }
    func superDecoder(forKey key: Key) throws -> any Decoder { try inner(key) }
    private func inner(_ key: Key) throws -> StrictDecoder {
        guard contains(key), let v = object[key.stringValue] else { throw DecodingError.keyNotFound(key, .init(codingPath: [], debugDescription: decoder.owner)) }
        return StrictDecoder(value: v, report: decoder.report, owner: "\(decoder.owner).\(key.stringValue)", keys: Keys())
    }
}

private struct Elements: UnkeyedDecodingContainer {
    let list: [JSONValue]
    let decoder: StrictDecoder
    var currentIndex = 0
    var codingPath: [any CodingKey] { [] }
    var count: Int? { list.count }
    var isAtEnd: Bool { currentIndex >= list.count }

    init(list: [JSONValue], decoder: StrictDecoder) {
        self.list = list
        self.decoder = decoder
    }
    mutating func decodeNil() throws -> Bool {
        guard !isAtEnd, list[currentIndex] == .null else { return false }
        currentIndex += 1
        return true
    }
    mutating func decode<T: Decodable>(_ type: T.Type) throws -> T {
        let r = try decoder.report.unbox(type, list[currentIndex], at: decoder.owner)
        currentIndex += 1
        return r
    }
    mutating func nestedContainer<N: CodingKey>(keyedBy type: N.Type) throws -> KeyedDecodingContainer<N> { try superDecoder().container(keyedBy: type) }
    mutating func nestedUnkeyedContainer() throws -> any UnkeyedDecodingContainer { try superDecoder().unkeyedContainer() }
    mutating func superDecoder() throws -> any Decoder {
        defer { currentIndex += 1 }
        return StrictDecoder(value: list[currentIndex], report: decoder.report, owner: decoder.owner, keys: Keys())
    }
}

private struct One: SingleValueDecodingContainer {
    let decoder: StrictDecoder
    var codingPath: [any CodingKey] { [] }
    func decodeNil() -> Bool { decoder.value == .null }
    func decode<T: Decodable>(_ type: T.Type) throws -> T { try decoder.report.unbox(type, decoder.value, at: decoder.owner) }
}
