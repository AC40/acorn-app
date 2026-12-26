import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("Thread display settings")
struct ThreadDisplayTests {
    @Test func storedTextKeepsEveryChoice() {
        var d = ThreadDisplay()
        #expect(ThreadDisplay(rawValue: d.rawValue) == d)
        d.toolCalls = .hidden
        d.showsThinking = false
        d.summaryModel = false
        d.summaryTokens = false
        #expect(ThreadDisplay(rawValue: d.rawValue) == d)
        // Text from another version: unknown parts are skipped, missing parts keep their default.
        #expect(ThreadDisplay(rawValue: "tools=line;later=1")?.toolCalls == .line)
        #expect(ThreadDisplay(rawValue: "tools=line")?.summaryTime == true)
        #expect(ThreadDisplay(rawValue: "")! == ThreadDisplay())
    }

    @MainActor @Test func summaryLineHasOnlyTheChosenParts() {
        let turn = TurnSummaryData(durationMs: 13_000, toolCalls: 3, brain: .acp("claude-acp"), usage: TokenUsage(inputTokens: 500, outputTokens: 155))
        var d = ThreadDisplay()
        #expect(TurnSummaryView.parts(turn, display: d) { _ in "Sonnet 5.5" } == ["13s", "3 tools", "Sonnet 5.5", "655 tokens"])
        d.summaryTools = false
        d.summaryTokens = false
        #expect(TurnSummaryView.parts(turn, display: d) { _ in "Sonnet 5.5" } == ["13s", "Sonnet 5.5"])
        d.summaryTime = false
        d.summaryModel = false
        #expect(TurnSummaryView.parts(turn, display: d) { _ in "Sonnet 5.5" }.isEmpty)
        #expect(!d.showsSummary)
    }

    @MainActor @Test func handoffLabelShowsOptionChangeWithinSameModel() {
        let options = [
            ModelOption(id: "thought_level", name: "Thinking", values: ["low", "medium", "high"], default: "medium"),
            ModelOption(id: "speed", name: "Fast Mode", values: ["false", "true"], default: "false"),
        ]
        let sources: (Brain) -> String = { $0.agentId == "codex-acp" ? "Codex" : "Antigravity" }
        let models: (Brain) -> String? = {
            switch $0.model {
            case "gemini-4-neon": "Gemini Neon"
            case "gemini-4-carbon": "Gemini Carbon"
            default: nil
            }
        }

        // Same model, option changed explicitly.
        let optSwitch = HandoffData(
            fromBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "medium"]),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "high"]),
            mode: .native
        )
        #expect(
            optSwitch.label(sourceName: sources, modelName: models, modelOptions: options)
                == "Gemini Neon · Thinking: Medium → High"
        )

        // Same model, from default (nil options) to explicit option.
        let fromDefault = HandoffData(
            fromBrain: .acp("antigravity-acp", model: "gemini-4-neon"),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "high"]),
            mode: .native
        )
        #expect(
            fromDefault.label(sourceName: sources, modelName: models, modelOptions: options)
                == "Gemini Neon · Thinking: Medium → High"
        )

        // Same model, non-native mode keeps carried-over detail.
        let optSummary = HandoffData(
            fromBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "medium"]),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "high"]),
            mode: .summary
        )
        #expect(
            optSummary.label(sourceName: sources, modelName: models, modelOptions: options)
                == "Gemini Neon · Thinking: Medium → High · context carried over"
        )

        // Different model, same source.
        let modelSwitch = HandoffData(
            fromBrain: .acp("antigravity-acp", model: "gemini-4-carbon"),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon"),
            mode: .native
        )
        #expect(
            modelSwitch.label(sourceName: sources, modelName: models, modelOptions: options)
                == "Switched from Gemini Carbon to Gemini Neon · same session"
        )

        // Different source.
        let sourceSwitch = HandoffData(
            fromBrain: .acp("codex-acp", model: "gpt-5"),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon"),
            mode: .summary
        )
        #expect(
            sourceSwitch.label(sourceName: sources, modelName: models, modelOptions: options)
                == "Switched from Codex to Antigravity · context carried over"
        )
    }
}
