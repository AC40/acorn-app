// swift-tools-version: 6.2
import PackageDescription

// AcornKit: models, API client, WebSocket client and live store (AcornKit),
// the design system and all shared views (AcornUI), and fixture data for
// previews and tests only (AcornFixtures, never linked into the apps).
//
// AcornVoice and AcornComputer live in the separate package apple/AcornModules
// (independent of this package); the app targets wire them in. AcornUI draws
// avatars with AcornTangram from that package, and AcornKit has its JSON type
// (AcornWire) from there.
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
        // What the apps and the modules share: AcornWire (JSON), AcornTangram (the drawing of the avatars).
        .package(path: "../AcornModules"),
    ],
    targets: [
        .target(
            name: "AcornKit",
            dependencies: [.product(name: "AcornWire", package: "AcornModules")],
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
                // The demo without a server (Tools/make-demo.py).
                .copy("Resources/Demo"),
            ],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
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
            dependencies: ["AcornKit"],
            resources: [.copy("Fixtures")],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
            ]
        ),
        // The window of the two tools below, and its picture.
        .target(
            name: "OffscreenWindow",
            path: "Tools/OffscreenWindow",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        // Screenshots of the real Mac UI against a live server, off screen (see main.swift).
        .executableTarget(
            name: "MacShots",
            dependencies: ["OffscreenWindow", "AcornKit", "AcornUI", "AcornApple", "AcornFixtures", "AppleFixtures"],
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
            dependencies: ["OffscreenWindow", "AcornKit", "AcornUI", "BenchKit"],
            path: "Tools/ThreadBench",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        // Timing of the most common actions, on the Mac and in an iPhone simulator (see main.swift).
        .executableTarget(
            name: "ActionBench",
            dependencies: ["AcornKit", "AcornUI", "AcornFixtures", "BenchKit"],
            path: "Tools/ActionBench",
            swiftSettings: [.swiftLanguageMode(.v6), .defaultIsolation(MainActor.self)]
        ),
        // Generated threads, live events and clocks for the two benches.
        .target(
            name: "BenchKit",
            dependencies: ["AcornKit"],
            path: "Tools/BenchKit",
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
            dependencies: ["AcornApple", "AcornKit", "AcornFixtures", "AppleFixtures"],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .testTarget(
            name: "AcornKitTests",
            dependencies: ["AcornKit", "AcornUI", "AcornFixtures"],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .testTarget(
            name: "AcornUISnapshotTests",
            dependencies: ["AcornKit", "AcornUI", "AcornFixtures", .product(name: "AcornSpeech", package: "AcornModules"), .product(name: "AcornTangram", package: "AcornModules")],
            // The accepted pictures are read where they lie (AcceptedPictures.swift).
            exclude: ["Accepted"],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
            ]
        ),
    ]
)
