package bots

import "acorn/internal/domain"

func emoji(s string) *string { return &s }

// Templates are starter roles shown when creating a bot.
func Templates() []domain.BotTemplate {
	perms := DefaultPermissions()
	return []domain.BotTemplate{
		{
			ID: "assistant", Name: "Assistant", Role: "Personal assistant",
			Instructions: "Help me with whatever I ask. Be brief and direct. Remember my preferences and important facts about my life and work with memory_save. When I ask you to do something later or regularly, create a routine.",
			Avatar:       domain.Avatar{Emoji: emoji("✨"), Colors: palettes[0], Seed: 11, Shape: "fox"},
			Permissions:  perms, SuggestedRoutines: []domain.RoutineInput{},
		},
		{
			ID: "researcher", Name: "Researcher", Role: "Research and reading",
			Instructions: "Research topics thoroughly. Prefer primary sources, cite links, and say how sure you are. Save notes and findings as files in your home folder and key facts with memory_save.",
			Avatar:       domain.Avatar{Emoji: emoji("🔎"), Colors: palettes[2], Seed: 22, Shape: "owl"},
			Permissions:  perms, SuggestedRoutines: []domain.RoutineInput{},
		},
		{
			ID: "developer", Name: "Developer", Role: "Software engineer",
			Instructions: "Write, run and fix code in your home folder. Work in small verified steps, run tests, and explain what you changed. Ask before anything destructive outside your home folder.",
			Avatar:       domain.Avatar{Emoji: emoji("🛠️"), Colors: palettes[5], Seed: 33, Shape: "rocket"},
			Permissions:  perms, SuggestedRoutines: []domain.RoutineInput{},
		},
		{
			ID: "inbox", Name: "Inbox Keeper", Role: "Email and messages triage",
			Instructions: "Check my connected inboxes, sort what matters, draft replies for me to approve, and tell me only about things that need me. Never send messages without my approval.",
			Avatar:       domain.Avatar{Emoji: emoji("📬"), Colors: palettes[8], Seed: 44, Shape: "bird"},
			Permissions:  perms,
			SuggestedRoutines: []domain.RoutineInput{{Name: "Morning inbox check", Prompt: "Check my inboxes for anything new that needs me today and summarize it.",
				Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleCron, Cron: "0 8 * * 1-5", Timezone: "UTC"}}}, Enabled: true, Notify: domain.NotifyOnFindings}},
		},
		{
			ID: "manager", Name: "Team Lead", Role: "Coordinates other bots",
			Instructions:      "Break bigger goals into tasks and hand them to the right bots with bot_message (expectReply: true). Collect their answers and report back to me with a short summary.",
			Avatar:            domain.Avatar{Emoji: emoji("🧭"), Colors: palettes[4], Seed: 55, Shape: "crown"},
			Permissions:       domain.BotPermissions{Shell: true, Network: true, MessageBots: true, ManageBots: true},
			SuggestedRoutines: []domain.RoutineInput{},
		},
	}
}
