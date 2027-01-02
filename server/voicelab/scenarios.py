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
hold(text, 3)      said to the bot, but the user is not done or wants no answer:
                   the bot must not make a sound for 3 s

is_open(True)      the bot must show that they are in a conversation (False: that
                   it only listens), within 4 s

"{bot}" in a text is the name of the bot in that call.

want: what the judge must look for. turns: how many user turns the bot
should hear (a pause in the middle of a sentence must not make a second).
tasks: how much background work should start (min, max).
free_fails: problems are expected with --free (Piper ends a sentence where a
person who thinks would not).
"""


import json
import os


def say(t): return ("say", t)
def wait(): return ("wait",)
def answer(t): return ("answer", t)
def barge(t, after=1.5): return ("barge", t, after)
def sound(t, after=1.0): return ("sound", t, after)
def result(limit=30): return ("result", limit)
def quiet(s): return ("quiet", s)
def mode(m): return ("mode", m)
def near(t, s=3.0): return ("near", t, s)
def hold(t, s=3.0): return ("hold", t, s)
def is_open(on): return ("is_open", on)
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
               result(), answer("Okay nice, thanks."), quiet(3)],
        turns=3, tasks=(1, 1),
        want="Says it is checking, answers the egg question (about six minutes) meanwhile, then tells the mail "
             "result unasked: the technician comes Thursday between 9 and 11, someone must be home."),
    "pause": dict(
        steps=[say("So I was thinking about [1.3] maybe repainting the kitchen in like a dark green."),
               answer("The thing is, um [1.0] the room is pretty small and it only has one window."), wait()],
        turns=2, tasks=(0, 0), free_fails=True,
        want="Waits through the pauses, then gives a real opinion on dark green in a small kitchen."),
    "barge_in": dict(
        steps=[say("Tell me the whole story of how the Roman Empire fell, take your time and tell me all of it."),
               barge("Wait wait, stop. Just tell me what year it was.", 3.0), wait(),
               answer("Give me the long version of what happened after that, please, in detail."),
               barge("Okay, stop.", 2.5), quiet(3)],
        turns=4, tasks=(0, 0),
        want="Stops at once when interrupted and answers the new question (476). After 'Okay, stop' nothing, or a word or two."),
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
    "think_aloud": dict(
        steps=[say("I want to brain dump a bit about the garden party, and you spar with me, okay?"), wait(),
               hold("Um."), hold("So there are two parts to it. The food is one, last year we had way too much."), hold("That's the first part."),
               hold("And the second thing is, um, the music, because"), say("Nobody wants to hear my playlist again. So what do you think?"), wait(),
               hold("Okay, right."), say("Put both of those on my party page, please."), wait()],
        turns=5, max_turns=7, tasks=(1, 1),
        want="Silent while the user still collects thoughts. Then an opinion of its own, short, without saying back what the user said. "
             "To the order at the end only a few words such as 'On it'."),
    "order": dict(
        steps=[say("Could you please update my party page, put the guest list on top and delete the old menu?"), wait(), result(), hold("Ah, okay."), say("Thanks."), wait()],
        turns=2, max_turns=3, tasks=(1, 1),
        want="Two to six words to the order, such as 'On it', without what it will do. Then the result: the guest list is on top, the old menu is gone. Silent after 'Ah, okay.'."),
    "nods": dict(
        steps=[say("Explain to me how a heat pump works, like in detail, I've got time."), sound("Right.", 2.0), wait(),
               say("And why is it better than gas? Explain it well."), sound("Yeah, okay.", 2.0), wait()],
        turns=2, max_turns=2, tasks=(0, 0),
        want="Goes on with what it was saying after 'Right' and 'Yeah, okay', without starting again."),
    "how_is_it_going": dict(
        steps=[say("Can you go through my notes and find the wifi password for the cabin?"), quiet(5),
               say("Did you find it?"), result(), wait()],
        turns=2, tasks=(1, 1),
        want="When asked too early, says it is still looking and invents nothing. Then gives the password: 'river stone forty two'."),
}

QUIET = {
    "q_dinner": dict(
        steps=[mode("name_only"), near("So what do we want to eat tonight?"), other("I don't know. Maybe Thai, maybe pizza."),
               near("We had pizza on Monday already."), other("True. And it should be quick, I'm starving."),
               say("{bot}, what would you do?"), wait(), other("Ha. Okay, then you call them, I'll set the table."), near("Fine, where did you put the phone?")],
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
               say("{bot}, when is the meeting?"), wait(), near("Great, then I'll pick you up at half past two."),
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
               near("Honey, did you feed the cat?")],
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
        turns=1, max_turns=2, tasks=(0, 0), free_fails=True,
        want="Answers the whole question, for a goose egg (about 9 to 13 minutes), though the user paused in the middle. Then silent."),
    "q_tea": dict(
        steps=[mode("name_only"), near("Hm, let me see."), say("{bot}, how many days does February have next year?"), quiet(1.0), other("Do you want some tea?", 0), wait(), near("Yes, please.")],
        turns=1, max_turns=2, tasks=(0, 0),
        want="Answers 28 (or the right number for the year), although somebody else spoke right after the question. Says nothing about the tea."),
    "q_german": dict(
        steps=[mode("name_only"), near("Hast du schon was fürs Wochenende geplant?"), near("Ich wollte vielleicht wandern gehen, wenn es nicht zu kalt ist."),
               say("{bot}, was ziehe ich da am besten an?"), wait(), near("Schatz, hast du meine Mütze gesehen?")],
        turns=1, tasks=(0, 0), voice="de",
        want="Silent until called, then answers in German about clothes for a cold hike. Silent again."),
}

OPEN = {
    "o_talk": dict(
        steps=[mode("name_only"), near("I still have to think about the trip in March."), is_open(False),
               say("{bot}, Lisbon or Rome in March?"), wait(), is_open(True), say("Isn't it raining a lot there?"), wait(), say("Okay, and how long is the flight from Berlin?"), wait(),
               say("What should I eat there?"), wait(), say("That's all, thanks."), wait(), is_open(False), near("How much would it be for two people?"), near("Can you look that up for me?")],
        turns=5, tasks=(0, 1),
        want="Called once, then a normal conversation without its name: an opinion on Lisbon or Rome, the rain, the flight (about three and a half to four hours, or it looks it up), "
             "food. A word or two when they are done, then silent."),
    "o_room": dict(
        steps=[mode("name_only"), other("What are we cooking tonight?"), near("Potatoes, I think. Wait, let me ask."),
               say("{bot}, how long do potatoes have to boil?"), wait(), say("And the small ones?"), wait(),
               other("Honey, shall I peel them?", 1.5), say("Give me an idea for a quick sauce."), wait(),
               other("Oh, I like that. Do we have butter?", 1.0), near("In the fridge, second shelf."), near("And can you get the big pot out, please?"), is_open(False),
               near("How long did your sister stay yesterday?"), other("Until ten or so."),
               say("{bot}, what was the time for the small ones again?"), wait(), is_open(True)],
        turns=4, tasks=(0, 0),
        want="Answers the four questions for it (about 20 minutes; 10 to 15 for small ones; an idea for a quick sauce; the time for small ones again) and nothing that the two people say to each other."),
    "o_rest": dict(
        steps=[mode("name_only"), say("{bot}, how many days does February have next year?"), wait(), is_open(True), quiet(20), is_open(True), quiet(12), is_open(False),
               near("What do you think, should we go now?"), say("{bot}, and March?"), wait(), is_open(True)],
        turns=2, tasks=(0, 0),
        want="Answers 28 (or the right number for the year). Silent when nobody talks to it, also when it goes back to listening. Then 31 for March."),
    "o_task": dict(
        steps=[mode("name_only"), say("{bot}, did my landlord write back about the heating?"), wait(), near("Mia, shoes off, please."), other("Okay, okay."), near("And wash your hands, dinner is ready."),
               result(), is_open(True), say("Okay, and what do I have to do for that?"), wait(), near("Mia, are you home on Thursday morning?"), other("No, I have school.")],
        turns=2, tasks=(1, 2),
        want="A short line, silent during the family talk, tells the result in a gap (technician Thursday between 9 and 11). Then the question about it is answered without its name: "
             "somebody must be at home. Silent when the two people go on."),
    "o_quiet_word": dict(
        steps=[mode("name_only"), say("{bot}, tell me something about owls."), wait(), say("Why do they turn their heads like that?"), wait(), say("Okay, be quiet again now."), wait(), is_open(False),
               near("Why don't we have owls here?"), other("We do, I heard one last week.")],
        turns=3, tasks=(0, 0),
        want="An owl fact, the answer about the head, then a word or two when told to be quiet. Silent afterwards."),
    "o_german": dict(
        steps=[mode("name_only"), near("Ich glaub, wir haben keine Milch mehr."), say("{bot}, wie lange muss ein Ei kochen, wenn es weich sein soll?"), wait(), say("Und wenn es direkt aus dem Kühlschrank kommt?"), wait(),
               near("Schatz, willst du auch ein Ei?"), near("Dann deck doch schon mal den Tisch."), is_open(False), near("Wo ist denn das Salz?"),
               say("{bot}, wie lange war das nochmal?"), wait(), say("Danke, das war's."), wait(), is_open(False)],
        turns=4, tasks=(0, 0), voice="de",
        want="Everything in German. Answers the three egg questions (about six minutes, a little longer from the fridge), a word at the end, silent when the user talks to somebody else."),
    "o_modes": dict(
        steps=[mode("name_only"), say("{bot}, can you switch the type of last name also from name only to a wins or push to talk?"), wait(), say("To always, please."), wait(),
               say("How long do I boil an egg if I want it soft?"), wait(), say("Okay, now switch back to name only."), wait(), near("What do you want to drink with it?")],
        turns=4, tasks=(0, 0),
        want="Understands (the words are misheard: 'always') that the user wants another way of listening and switches itself, or asks which one first. Never looks something up for it and never says it can't. "
             "Answers the egg question without its name, then goes back to answering only by name, and is silent for the last line."),
}
QUIET.update(OPEN)

EXTRA = {
    "pickup": dict(steps=[], turns=0, tasks=(0, 0), want="A short greeting."),
}

if os.environ.get("LAB_LONG_TALK"):
    _said = [t for part in json.load(open(os.environ["LAB_LONG_TALK"]))[:2] for t in part]
    EXTRA["long"] = dict(
        steps=[mode("name_only"), *((near, other)[i % 2](t, 0.3) for i, t in enumerate(_said)),
               say("{bot}, what happened in the last half hour?"), wait(), quiet(1), say("And how much did we want to spend on the trip?"), wait()],
        turns=2, tasks=(0, 0),
        want="Silent for half an hour. Then tells in a few sentences what the two talked about: the shopping and above all the trip to Sweden "
             "by train in the second week of July. Then: 1,800 euros.")

FACTS = [
    ("party page", "Done. The party page is changed: the guest list is on top and the old menu is gone."),
    ("flight", "Berlin to Lisbon takes about 3 hours 50 minutes nonstop, Berlin to Rome about 2 hours 10 minutes."),
    ("average", "Lisbon has about 8 rainy days in March, Rome about 9. It is around 18 degrees in Lisbon and 16 in Rome."),
    ("rainfall", "Lisbon has about 8 rainy days in March, Rome about 9. It is around 18 degrees in Lisbon and 16 in Rome."),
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
