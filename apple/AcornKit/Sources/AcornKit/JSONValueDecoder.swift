// Whoever uses AcornKit gets the JSON type with it.
@_exported import AcornWire
import Foundation

extension JSONValue {
    /// Converts any Encodable value to a JSONValue.
    public init<T: Encodable>(encoding value: T) throws {
        let data = try AcornJSON.encoder.encode(value)
        self = try AcornJSON.decoder.decode(JSONValue.self, from: data)
    }

    /// Decodes this value into a Decodable type.
    public func decode<T: Decodable>(_ type: T.Type = T.self) throws -> T { try JSONValueDecoder.decode(type, from: self) }
}

/// Reads a `Decodable` straight out of a `JSONValue`.
///
/// Every item of a thread has free-form `data` that becomes a typed payload.
/// To write that value out as text and to parse the text again took most of
/// the time a page of a thread needed. The rules are those of
/// `AcornJSON.decoder`: dates are RFC 3339, data is base64.
struct JSONValueDecoder: Decoder {
    let value: JSONValue
    fileprivate var path = Path.root
    var codingPath: [any CodingKey] { path.keys }
    var userInfo: [CodingUserInfoKey: Any] { [:] }

    init(_ value: JSONValue) { self.value = value }

    fileprivate init(_ value: JSONValue, _ path: Path) {
        self.value = value
        self.path = path
    }

    static func decode<T: Decodable>(_ type: T.Type, from value: JSONValue) throws -> T { try JSONValueDecoder(value).read(type) }

    func container<Key: CodingKey>(keyedBy type: Key.Type) throws -> KeyedDecodingContainer<Key> {
        guard case .object(let object) = value else { throw mismatch([String: JSONValue].self) }
        return KeyedDecodingContainer(Keyed(object: object, path: path))
    }

    func unkeyedContainer() throws -> any UnkeyedDecodingContainer {
        guard case .array(let array) = value else { throw mismatch([JSONValue].self) }
        return Unkeyed(array: array, path: path)
    }

    func singleValueContainer() throws -> any SingleValueDecodingContainer { self }

    /// A value of any type; those that JSON has no form of its own for are read as `AcornJSON.decoder` reads them.
    fileprivate func read<T: Decodable>(_ type: T.Type) throws -> T {
        if type == JSONValue.self { return value as! T }
        if type == Date.self {
            let text = try string()
            guard let date = RFC3339.parse(text) else { throw corrupted("Bad RFC 3339 date: \(text)") }
            return date as! T
        }
        if type == URL.self {
            guard let url = URL(string: try string()) else { throw corrupted("Invalid URL string.") }
            return url as! T
        }
        if type == Data.self {
            guard let data = Data(base64Encoded: try string()) else { throw corrupted("Encountered Data is not valid Base64.") }
            return data as! T
        }
        if type == Decimal.self { return Decimal(try number(Double.self)) as! T }
        return try T(from: self)
    }

    fileprivate func string() throws -> String {
        guard case .string(let s) = value else { throw mismatch(String.self) }
        return s
    }

    fileprivate func bool() throws -> Bool {
        guard case .bool(let b) = value else { throw mismatch(Bool.self) }
        return b
    }

    fileprivate func number<N>(_ type: N.Type) throws -> Double {
        guard case .number(let n) = value else { throw mismatch(type) }
        return n
    }

    fileprivate func integer<N: FixedWidthInteger>(_ type: N.Type) throws -> N {
        guard let n = N(exactly: try number(type)) else { throw corrupted("The number does not fit in \(type).") }
        return n
    }

    // MARK: Errors

    private func mismatch(_ wanted: Any.Type) -> DecodingError {
        let context = DecodingError.Context(codingPath: codingPath, debugDescription: "Expected \(wanted), found \(value.kindName).")
        return value.isNull ? .valueNotFound(wanted, context) : .typeMismatch(wanted, context)
    }

    private func corrupted(_ text: String) -> DecodingError { .dataCorrupted(.init(codingPath: codingPath, debugDescription: text)) }

    /// Where a value stands. The list of keys is made only for an error.
    fileprivate indirect enum Path {
        case root
        case key(any CodingKey, in: Path)

        var keys: [any CodingKey] {
            var out: [any CodingKey] = [], at = self
            while case .key(let key, let parent) = at {
                out.append(key)
                at = parent
            }
            return out.reversed()
        }
    }
}

private extension JSONValue {
    var kindName: String {
        switch self {
        case .null: "null"
        case .bool: "a bool"
        case .number: "a number"
        case .string: "a string"
        case .array: "an array"
        case .object: "an object"
        }
    }
}

extension JSONValueDecoder: SingleValueDecodingContainer {
    func decodeNil() -> Bool { value.isNull }
    func decode(_ type: Bool.Type) throws -> Bool { try bool() }
    func decode(_ type: String.Type) throws -> String { try string() }
    func decode(_ type: Double.Type) throws -> Double { try number(type) }
    func decode(_ type: Float.Type) throws -> Float { Float(try number(type)) }
    func decode(_ type: Int.Type) throws -> Int { try integer(type) }
    func decode(_ type: Int8.Type) throws -> Int8 { try integer(type) }
    func decode(_ type: Int16.Type) throws -> Int16 { try integer(type) }
    func decode(_ type: Int32.Type) throws -> Int32 { try integer(type) }
    func decode(_ type: Int64.Type) throws -> Int64 { try integer(type) }
    func decode(_ type: UInt.Type) throws -> UInt { try integer(type) }
    func decode(_ type: UInt8.Type) throws -> UInt8 { try integer(type) }
    func decode(_ type: UInt16.Type) throws -> UInt16 { try integer(type) }
    func decode(_ type: UInt32.Type) throws -> UInt32 { try integer(type) }
    func decode(_ type: UInt64.Type) throws -> UInt64 { try integer(type) }
    func decode<T: Decodable>(_ type: T.Type) throws -> T { try read(type) }
}

private struct Keyed<Key: CodingKey>: KeyedDecodingContainerProtocol {
    let object: [String: JSONValue]
    let path: JSONValueDecoder.Path
    var codingPath: [any CodingKey] { path.keys }
    var allKeys: [Key] { object.keys.compactMap(Key.init(stringValue:)) }

    func contains(_ key: Key) -> Bool { object[key.stringValue] != nil }

    private func at(_ key: Key) throws -> JSONValueDecoder {
        guard let value = object[key.stringValue] else {
            throw DecodingError.keyNotFound(key, .init(codingPath: codingPath, debugDescription: "No value associated with key \(key.stringValue)."))
        }
        return JSONValueDecoder(value, .key(key, in: path))
    }

    func decodeNil(forKey key: Key) throws -> Bool { try at(key).value.isNull }
    func decode(_ type: Bool.Type, forKey key: Key) throws -> Bool { try at(key).bool() }
    func decode(_ type: String.Type, forKey key: Key) throws -> String { try at(key).string() }
    func decode(_ type: Double.Type, forKey key: Key) throws -> Double { try at(key).number(type) }
    func decode(_ type: Float.Type, forKey key: Key) throws -> Float { Float(try at(key).number(type)) }
    func decode(_ type: Int.Type, forKey key: Key) throws -> Int { try at(key).integer(type) }
    func decode(_ type: Int8.Type, forKey key: Key) throws -> Int8 { try at(key).integer(type) }
    func decode(_ type: Int16.Type, forKey key: Key) throws -> Int16 { try at(key).integer(type) }
    func decode(_ type: Int32.Type, forKey key: Key) throws -> Int32 { try at(key).integer(type) }
    func decode(_ type: Int64.Type, forKey key: Key) throws -> Int64 { try at(key).integer(type) }
    func decode(_ type: UInt.Type, forKey key: Key) throws -> UInt { try at(key).integer(type) }
    func decode(_ type: UInt8.Type, forKey key: Key) throws -> UInt8 { try at(key).integer(type) }
    func decode(_ type: UInt16.Type, forKey key: Key) throws -> UInt16 { try at(key).integer(type) }
    func decode(_ type: UInt32.Type, forKey key: Key) throws -> UInt32 { try at(key).integer(type) }
    func decode(_ type: UInt64.Type, forKey key: Key) throws -> UInt64 { try at(key).integer(type) }
    func decode<T: Decodable>(_ type: T.Type, forKey key: Key) throws -> T { try at(key).read(type) }

    func nestedContainer<Nested: CodingKey>(keyedBy type: Nested.Type, forKey key: Key) throws -> KeyedDecodingContainer<Nested> { try at(key).container(keyedBy: type) }
    func nestedUnkeyedContainer(forKey key: Key) throws -> any UnkeyedDecodingContainer { try at(key).unkeyedContainer() }
    func superDecoder(forKey key: Key) throws -> any Decoder { try at(key) }
    func superDecoder() throws -> any Decoder {
        JSONValueDecoder(object["super"] ?? .null, .key(Place(stringValue: "super"), in: path))
    }
}

private struct Unkeyed: UnkeyedDecodingContainer {
    let array: [JSONValue]
    let path: JSONValueDecoder.Path
    private(set) var currentIndex = 0
    var codingPath: [any CodingKey] { path.keys }
    var count: Int? { array.count }
    var isAtEnd: Bool { currentIndex >= array.count }

    init(array: [JSONValue], path: JSONValueDecoder.Path) {
        self.array = array
        self.path = path
    }

    /// Reads the value it stands at, and goes on only when that went well.
    private mutating func next<T>(_ read: (JSONValueDecoder) throws -> T) throws -> T {
        guard !isAtEnd else {
            throw DecodingError.valueNotFound(T.self, .init(codingPath: codingPath, debugDescription: "Unkeyed container is at end."))
        }
        let out = try read(JSONValueDecoder(array[currentIndex], .key(Place(intValue: currentIndex), in: path)))
        currentIndex += 1
        return out
    }

    mutating func decodeNil() throws -> Bool {
        guard !isAtEnd else { return try next { $0.value.isNull } }
        guard array[currentIndex].isNull else { return false }
        currentIndex += 1
        return true
    }
    mutating func decode(_ type: Bool.Type) throws -> Bool { try next { try $0.bool() } }
    mutating func decode(_ type: String.Type) throws -> String { try next { try $0.string() } }
    mutating func decode(_ type: Double.Type) throws -> Double { try next { try $0.number(type) } }
    mutating func decode(_ type: Float.Type) throws -> Float { try next { Float(try $0.number(type)) } }
    mutating func decode(_ type: Int.Type) throws -> Int { try next { try $0.integer(type) } }
    mutating func decode(_ type: Int8.Type) throws -> Int8 { try next { try $0.integer(type) } }
    mutating func decode(_ type: Int16.Type) throws -> Int16 { try next { try $0.integer(type) } }
    mutating func decode(_ type: Int32.Type) throws -> Int32 { try next { try $0.integer(type) } }
    mutating func decode(_ type: Int64.Type) throws -> Int64 { try next { try $0.integer(type) } }
    mutating func decode(_ type: UInt.Type) throws -> UInt { try next { try $0.integer(type) } }
    mutating func decode(_ type: UInt8.Type) throws -> UInt8 { try next { try $0.integer(type) } }
    mutating func decode(_ type: UInt16.Type) throws -> UInt16 { try next { try $0.integer(type) } }
    mutating func decode(_ type: UInt32.Type) throws -> UInt32 { try next { try $0.integer(type) } }
    mutating func decode(_ type: UInt64.Type) throws -> UInt64 { try next { try $0.integer(type) } }
    mutating func decode<T: Decodable>(_ type: T.Type) throws -> T { try next { try $0.read(type) } }

    mutating func nestedContainer<Nested: CodingKey>(keyedBy type: Nested.Type) throws -> KeyedDecodingContainer<Nested> { try next { try $0.container(keyedBy: type) } }
    mutating func nestedUnkeyedContainer() throws -> any UnkeyedDecodingContainer { try next { try $0.unkeyedContainer() } }
    mutating func superDecoder() throws -> any Decoder { try next { $0 } }
}

/// A place in an array, for the path in an error.
private struct Place: CodingKey {
    var stringValue: String
    var intValue: Int?
    init(stringValue: String) { self.stringValue = stringValue }
    init(intValue: Int) {
        stringValue = "Index \(intValue)"
        self.intValue = intValue
    }
}
