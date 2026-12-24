"""The calls the lab makes. Each step is one of:

say(text)          speak; "[1.2]" inside the text is a pause of 1.2 s
wait()             until the bot has answered and is quiet again
answer(text)       wait(), then say(text) after a short human gap
barge(text, 1.5)   speak over the bot after it has talked for 1.5 s
sound(text, 1.0)   a noise the user makes while the bot talks ("[coughs]")
result(20)         until the background work was done and told
quiet(3)           do nothing for 3 s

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
