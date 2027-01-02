public struct NewWordsEdge: Equatable, Sendable {
    public static let softEdge = 12.0
    public var letters: Int
    public var reach: Double

    public init(letters: Int, reach: Double) {
        self.letters = letters
        self.reach = reach
    }

    public static func reach(over letters: Int) -> Double { Double(letters) + softEdge }

    public var isPast: Bool { reach >= Self.reach(over: letters) }

    public func opacity(at place: Int, of places: Int) -> Double {
        let letter = Double(place) / Double(max(places, 1)) * Double(letters)
        return min(max((reach - letter) / Self.softEdge, 0), 1)
    }
}
