import Testing
@testable import AcornKit

@Suite("Short model names")
struct BrainNamesTests {
    @Test(arguments: [
        ("Default (recommended)", "Opus 5.5", "Opus 5.5"),
        ("Default (recommended)", "Opus 5.5 with 1M context · Best for hard work", "Opus 5.5"),
        ("Default (recommended)", "Picks the best model for you", "Default"),
        ("Default (recommended)", nil, "Default"),
        ("Sonnet 5.5", "Most efficient for simpler tasks", "Sonnet 5.5"),
    ] as [(String, String?, String)])
    func short(name: String, description: String?, want: String) {
        #expect(BrainNames.short(name, description: description) == want)
    }
}
