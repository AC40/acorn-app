struct RecentCache<Key: Hashable, Value> {
    private let sure: Int
    private var new: [Key: Value] = [:]
    private var old: [Key: Value] = [:]

    init(sure: Int) { self.sure = sure }

    subscript(key: Key) -> Value? {
        mutating get {
            if let value = new[key] { return value }
            guard let value = old[key] else { return nil }
            keep(value, key)
            return value
        }
        set {
            old[key] = nil
            if let newValue { keep(newValue, key) } else { new[key] = nil }
        }
    }

    private mutating func keep(_ value: Value, _ key: Key) {
        if new.count >= sure, new[key] == nil {
            old = new
            new = [:]
        }
        new[key] = value
        old[key] = nil
    }
}

struct TextCache<Value> {
    private var made: RecentCache<String, Value>
    private var last = ""

    init(sure: Int) { made = RecentCache(sure: sure) }

    subscript(text: String) -> Value? {
        mutating get { made[text] }
        set {
            if !last.isEmpty, text.utf8.starts(with: last.utf8) { made[last] = nil }
            made[text] = newValue
            last = text
        }
    }
}
