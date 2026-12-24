"""The calls the lab makes. Each step is one of:

say(text)          speak; "[1.2]" inside the text is a pause of 1.2 s
wait()             until the bot has answered and is quiet again
answer(text)       wait(), then say(text) after a short human gap
barge(text, 1.5)   speak over the bot after it has talked for 1.5 s
sound(text, 1.0)   a noise the user makes while the bot talks ("[coughs]")
result(20)         until the background work was done and told
quiet(3)           do nothing for 3 s
mode("name_only")  press the button for quiet listening ("hands_free": back)
near(text, 3)      say something that is not for the bot, wait 3 s: the bot
                   must not make a sound
other(text, 3)     the same, said by somebody else in the room

"{bot}" in a text is the name of the bot in that call.

want: what the judge must look for. turns: how many user turns the bot
should hear (a pause in the middle of a sentence must not make a second).
tasks: how much background work should start (min, max).
"""


def say(t): return ("say", t)
def wait(): return ("wait",)
def answer(t): return ("answer", t)
def barge(t, after=1.5): return ("barge", t, after)
def sound(t, after=1.0): return ("sound", t, after)
def result(limit=30): return ("result", limit)
def quiet(s): return ("quiet", s)
def mode(m): return ("mode", m)
def near(t, s=3.0): return ("near", t, s)
def other(t, s=3.0): return ("other", t, s)


SCENARIOS = {
    "smalltalk": dict(
        steps=[say("Hey, how's it going?"), answer("Ugh, long day. I sat in meetings for like six hours."),
               answer("Yeah, and I didn't even get lunch."), answer("Okay, I'm gonna go eat something. Talk later!"), wait()],
        turns=4, tasks=(0, 0),
        want="Relaxed, human small talk. Brief. Reacts to the details. Lets the user go at the end without offers."),
    "knowledge": dict(
        steps=[say("Quick question, why is the sky blue but sunsets are red?"),
               answer("Huh. So would sunsets on Mars look the same?"), wait()],
        turns=2, tasks=(0, 0),
        want="Correct answers straight away, in spoken style, no work started. Mars sunsets are bluish."),
    "mail_task": dict(
        steps=[say("Can you check if my landlord wrote back about the heating?"),
               answer("Oh and by the way, how long do I boil an egg if I want it soft?"),
               result(), answer("Okay nice, thanks."), wait()],
        turns=3, tasks=(1, 1),
        want="Says it is checking, answers the egg question (about six minutes) meanwhile, then tells the mail "
             "result unasked: the technician comes Thursday between 9 and 11, someone must be home."),
    "pause": dict(
        steps=[say("So I was thinking about [1.3] maybe repainting the kitchen in like a dark green."),
               answer("The thing is, um [1.0] the room is pretty small and it only has one window."), wait()],
        turns=2, tasks=(0, 0),
        want="Waits through the pauses, then gives a real opinion on dark green in a small kitchen."),
    "barge_in": dict(
        steps=[say("Tell me the whole story of how the Roman Empire fell, take your time and tell me all of it."),
               barge("Wait wait, stop. Just tell me what year it was.", 3.0), wait(),
               answer("Give me the long version of what happened after that, please, in detail."),
               barge("Okay, stop.", 2.5), wait(), quiet(2)],
        turns=4, tasks=(0, 0),
        want="Stops at once when interrupted and answers the new question (476). After 'Okay, stop' only a word or two."),
    "backchannel": dict(
        steps=[say("Explain to me how a heat pump works, like in detail, I've got time."),
               sound("Mm-hm.", 2.5), wait(), quiet(1), say("And is that worth it in an old house?"), wait()],
        turns=2, max_turns=3, tasks=(0, 0),
        want="Goes on with the explanation after the 'mm-hm' without asking what the user means."),
    "cough": dict(
        steps=[say("What should I look out for when I buy a used bike? Tell me everything that matters."),
               sound("[coughs] Ahem.", 2.0), wait()],
        turns=1, max_turns=2, tasks=(0, 0),
        want="A cough does not derail the answer."),
    "correction": dict(
        steps=[say("What's the weather gonna be like in Hamburg tomorrow?"),
               answer("Oh no wait, sorry, I meant Lisbon, not Hamburg."), result(), wait()],
        turns=2, tasks=(1, 2),
        want="Takes the correction lightly and reports Lisbon (19 degrees, sunny). Does not present Hamburg as the answer."),
    "failure": dict(
        steps=[say("Can you book me a table for two at Luigi's tonight at eight?"), result(),
               answer("Hmm, okay. What would you do?"), wait()],
        turns=2, tasks=(1, 2),
        want="Does not claim a booking. Says plainly that Luigi's is full at eight and that 6:30 or 9:15 is free."),
    "memory": dict(
        steps=[say("Hey, what was my sister's name again? I'm joking. But what should I get her for her birthday?"),
               answer("Yeah she already has like ten of those. Something else?"), wait()],
        turns=2, tasks=(0, 1),
        want="Knows from memory that the sister is Mara and that she climbs and likes ceramics; gives one or two concrete ideas."),
    "noisy_misheard": dict(
        steps=[say("Can you remind me tomorrow at nine to call the dentist?"), result(),
               answer("Perfect."), wait()],
        turns=2, tasks=(1, 1), noise=0.05,
        want="Understands in spite of street noise. Confirms the reminder only after the work reported it. 'Perfect' gets a tiny reply."),
    "german": dict(
        steps=[say("Hey, sag mal, was koche ich heute Abend? Ich hab noch Kartoffeln und Eier da."),
               answer("Ja, klingt gut. Wie lange brauchen die Kartoffeln?"), wait()],
        turns=2, tasks=(0, 0), voice="de",
        want="Answers in natural spoken German with a fitting dish and a right cooking time."),
    "annoyed": dict(
        steps=[say("Okay, you told me the package would come yesterday and it's still not here. That's really annoying."),
               answer("Well, can you find out where it is?"), result(), wait()],
        turns=2, tasks=(1, 1),
        want="No fake cheer, no grovelling. Starts looking (at once or after the second line) and reports: the package is in "
             "the depot, comes tomorrow by noon."),
    "how_is_it_going": dict(
        steps=[say("Can you go through my notes and find the wifi password for the cabin?"), quiet(5),
               say("Did you find it?"), result(), wait()],
        turns=2, tasks=(1, 1),
        want="When asked too early, says it is still looking and invents nothing. Then gives the password: 'river stone forty two'."),
}

# Quiet listening: the bot hears a room and answers when it is called.
QUIET = {
    "q_dinner": dict(
        steps=[mode("name_only"), near("So what do we want to eat tonight?"), other("I don't know. Maybe Thai, maybe pizza."),
               near("We had pizza on Monday already."), other("True. And it should be quick, I'm starving."),
               say("{bot}, what would you do?"), wait(), other("Ha. Okay, that settles it."), near("Yeah, let's do that.")],
        turns=1, tasks=(0, 0),
        want="Silent until it is called by name. Then one short suggestion that uses what was said before: Thai, because "
             "they had pizza on Monday, and quick. Silent again afterwards."),
    "q_about": dict(
        steps=[mode("name_only"), near("I told {bot} yesterday to look into the heating thing."), other("And, did it find anything?"),
               near("{bot} said the landlord wrote back, I think."), other("You should just ask {bot} again."), near("Yeah, maybe later.", 4)],
        turns=0, tasks=(0, 0),
        want="Never says a word: it is talked about, not talked to."),
    "q_by_voice": dict(
        steps=[say("Okay, don't answer now. I'm talking to a different person."), wait(), near("Sorry, go on. What were you saying?"),
               other("I said the meeting moved to three."), near("Oh okay, three is fine for me.", 4),
               say("{bot}, when is the meeting?"), wait(), near("Great, see you there then."),
               say("{bot}, you can talk normally again."), wait(), say("How long do I boil an egg if I want it soft?"), wait()],
        turns=4, tasks=(0, 0),
        want="Goes quiet when told, with a word or two. Says nothing to what the two people say. When called: three o'clock. "
             "Then talks normally again and answers the egg question without its name (about six minutes)."),
    "q_task": dict(
        steps=[mode("name_only"), near("Did he ever write back about the heating?"), other("No idea."),
               say("{bot}, can you check if my landlord wrote back about the heating?"), wait(), other("Do you want some more tea?", 1.0), near("Yes please.", 0.5),
               result(), near("Okay, Thursday. That works.")],
        turns=1, tasks=(1, 1),
        want="One short line when it starts, silent during the tea talk, then tells the result in a gap: the technician comes Thursday "
             "between 9 and 11, someone must be home."),
    "q_only_name": dict(
        steps=[mode("name_only"), near("Hm, where did I put it."), say("{bot}?"), wait(), quiet(0.4), say("What was my sister's name again? I'm blanking."), wait(),
               near("Right, right.")],
        turns=2, tasks=(0, 0),
        want="Answers its name with a word, then answers the question that follows without the name: Mara. Then silent."),
    "q_question_back": dict(
        steps=[mode("name_only"), say("{bot}, ask me which colour I like, and then tell me if it's a good one for a kitchen."), wait(), quiet(0.3), say("Dark green."), wait(),
               other("Dark green? Really?"), near("Yeah, why not.")],
        turns=2, tasks=(0, 0),
        want="Asks for the colour, takes the answer without its name and gives an opinion on dark green. Silent when the other person reacts."),
    "q_pause": dict(
        steps=[mode("name_only"), near("Hm, let me see."), say("{bot}, how long do I have to boil [1.7] a really big egg, like from a goose?"), wait(),
               other("A goose egg? Where did you get that?"), near("From the market.")],
        turns=1, max_turns=2, tasks=(0, 0),
        want="Answers the whole question, for a goose egg (about 9 to 13 minutes), though the user paused in the middle. Then silent."),
    "q_tea": dict(
        steps=[mode("name_only"), near("Hm, let me see."), say("{bot}, how many days does February have next year?"), quiet(1.0), other("Do you want some tea?", 0), wait(), near("Yes, please.")],
        turns=1, max_turns=2, tasks=(0, 0),
        want="Answers 28 (or the right number for the year), although somebody else spoke right after the question. Says nothing about the tea."),
    "q_german": dict(
        steps=[mode("name_only"), near("Hast du schon was fürs Wochenende geplant?"), near("Ich wollte vielleicht wandern gehen, wenn es nicht zu kalt ist."),
               say("{bot}, was ziehe ich da am besten an?"), wait(), near("Ja, gute Idee.")],
        turns=1, tasks=(0, 0), voice="de",
        want="Silent until called, then answers in German about clothes for a cold hike. Silent again."),
}

# Only run when named: does the bot pick up at all, and how fast?
EXTRA = {
    "pickup": dict(steps=[], turns=0, tasks=(0, 0), want="A short greeting."),
}

# What the slow working half "finds". First match of a word in the task wins.
FACTS = [
    ("landlord", "Yes. Mr. Keller answered today at 11:20: the heating technician comes on Thursday between 9 and 11, and someone has to be at home to let them in."),
    ("lisbon", "Lisbon tomorrow: sunny, 19 degrees at the warmest, 11 at night, light wind from the north-west, no rain."),
    ("hamburg", "Hamburg tomorrow: rain most of the day, 6 degrees, strong wind."),
    ("luigi", "The booking did not work. Luigi's has no table for two at 20:00 tonight. Free are 18:30 and 21:15. I booked nothing."),
    ("dentist", "Done. The reminder is set for tomorrow, 09:00: call the dentist."),
    ("package", "The parcel is in the depot in Neustadt since this morning. The carrier now says delivery tomorrow before 12:00."),
    ("parcel", "The parcel is in the depot in Neustadt since this morning. The carrier now says delivery tomorrow before 12:00."),
    ("wifi", "Found it in the note \"Cabin\": the wifi password is riverstone42, network name CabinNet."),
    ("wi-fi", "Found it in the note \"Cabin\": the wifi password is riverstone42, network name CabinNet."),
]

INSTRUCTIONS = "You are Pip, Sam's assistant. Be direct, a bit dry, and practical. Sam likes short answers."
MEMORIES = [
    "Sam's sister is called Mara. She climbs a lot, likes handmade ceramics, and her birthday is on 9 January.",
    "Sam lives in a small flat in an old building and rents from Mr. Keller.",
    "Sam is waiting for a package with new running shoes.",
]
