import Foundation
import Testing
@testable import AcornRecorder

@Suite("The language of the live transcript")
struct LanguageTests {
    private let english = Locale(identifier: "en_US"), german = Locale(identifier: "de_DE")

    private func pick(_ en: (String, Double), _ de: (String, Double)) -> LanguagePick? {
        LanguagePick([HeardAs(locale: english, text: en.0, confidence: en.1), HeardAs(locale: german, text: de.0, confidence: de.1)])
    }

    @Test func germanHeardByTheEnglishEarIsGerman() {
        let p = pick(("Schleg stu tatzechlich gin tag ging den zembaum. Uder va paslu.", 0.43), ("Schlägst du tatsächlich jeden Tag gegen denselben Baum?", 0.99))
        #expect(p?.locale == german && p?.isClear == true)
    }

    @Test func englishThatTheGermanEarWritesWellIsEnglish() {
        let p = pick(("Hello, can you hear me? Yes, I can hear you now. Good morning, everyone.", 0.93), ("Hello, can you hear me? Yes, I can hear you now. Good morning everyone.", 0.95))
        #expect(p?.locale == english && p?.isClear == true)
    }

    @Test func aShortWordIsNotEnough() {
        #expect(pick(("Okay.", 0.9), ("Okay.", 0.4))?.isClear == false)
    }

    @Test func withoutWordsTheFirstLanguageOfTheDeviceStays() {
        let p = pick(("", 0), ("", 0))
        #expect(p?.locale == english && p?.isClear == false)
    }
}
