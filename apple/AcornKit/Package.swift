// swift-tools-version: 6.2
import PackageDescription

// AcornKit: models, API client, WebSocket client and live store (AcornKit),
// the design system and all shared views (AcornUI), and fixture data for
// previews and tests only (AcornFixtures, never linked into the apps).
//
// AcornVoice and AcornComputer live in the separate package apple/AcornModules
// (independent of this package); the app targets wire them in. AcornUI draws
// avatars with AcornTangram from that package.
let package = Package(
    name: "AcornKit",
    defaultLocalization: "en",
    platforms: [.macOS(.v26), .iOS(.v26)],
    products: [
        .library(name: "AcornKit", targets: ["AcornKit"]),
        .library(name: "AcornUI", targets: ["AcornUI"]),
        .library(name: "AcornFixtures", targets: ["AcornFixtures"]),
        .library(name: "AcornApple", targets: ["AcornApple"]),
    ],
    dependencies: [
        // AcornTangram: the one drawing of the avatars, shared with voice mode and the computer overlay.
        .package(path: "../AcornModules"),
    ],
    targets: [
        .target(
            name: "AcornKit",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .target(
            name: "AcornUI",
            dependencies: ["AcornKit", .product(name: "AcornBlob", package: "AcornModules"), .product(name: "AcornTangram", package: "AcornModules"), .product(name: "AcornSpeech", package: "AcornModules")],
            // Logos of agents, model providers and services (see Tools/make-logos.mjs).
            resources: [
                .copy("Resources/Logos"),
                // Mermaid and MathJax for diagrams and math, offline (LICENSES.txt).
                .copy("Resources/Drawing"),
            ],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
                // Only files that import AcornBlob see its `Color(hex:)` (AcornUI has its own).
                .enableUpcomingFeature("MemberImportVisibility"),
            ]
        ),
        // The user's Apple data for bots: calendar, reminders, contacts, notes,
        // mail, messages, location, Health (PROTOCOL.md, "Apple data").
        .target(
            name: "AcornApple",
            dependencies: ["AcornKit"],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .target(
            name: "AcornFixtures",
            dependencies: ["AcornKit", "AcornUI"],
            resources: [.copy("Fixtures")],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
            ]
        ),
        // Real-run check of the Mac UI against a live server, off screen (see main.swift).
        .executableTarget(
            name: "MacLiveCheck",
            dependencies: ["AcornKit", "AcornUI", .product(name: "AcornComputer", package: "AcornModules")],
            path: "Tools/MacLiveCheck",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        // Screenshots of the real Mac UI against a live server, off screen (see main.swift).
        .executableTarget(
            name: "MacShots",
            dependencies: ["AcornKit", "AcornUI", "AcornApple", "AcornFixtures", "AppleFixtures", .product(name: "AcornSpeech", package: "AcornModules")],
            path: "Tools/MacShots",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        // The iPhone installer of the Mac app on its own (see main.swift).
        .executableTarget(
            name: "PhoneCheck",
            dependencies: ["AcornKit"],
            path: "Tools/PhoneCheck",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        // Timing of the Mac thread with a long generated thread, off screen (see main.swift).
        .executableTarget(
            name: "ThreadBench",
            dependencies: ["AcornKit", "AcornUI"],
            path: "Tools/ThreadBench",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        // A device with made-up data and the real code, for a real run against
        // a scratch server (see main.swift).
        .target(
            name: "AppleFixtures",
            dependencies: ["AcornApple", "AcornKit"],
            path: "Tools/AppleFixtures",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .executableTarget(
            name: "AppleBridge",
            dependencies: ["AcornApple", "AcornKit", "AppleFixtures"],
            path: "Tools/AppleBridge",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .testTarget(
            name: "AcornAppleTests",
            dependencies: ["AcornApple", "AcornKit", "AppleFixtures"],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .testTarget(
            name: "AcornKitTests",
            dependencies: ["AcornKit", "AcornFixtures"],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .testTarget(
            name: "AcornUISnapshotTests",
            dependencies: ["AcornKit", "AcornUI", "AcornFixtures", .product(name: "AcornSpeech", package: "AcornModules"), .product(name: "AcornTangram", package: "AcornModules")],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
            ]
        ),
    ]
)
