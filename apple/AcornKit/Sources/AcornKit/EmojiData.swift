// The names of all emoji, made from GitHub's gemoji (db/emoji.json).
// One line for each: the emoji, its short names, what it shows, more words.
//
// Copyright (c) 2019 GitHub, Inc.
//
// Permission is hereby granted, free of charge, to any person
// obtaining a copy of this software and associated documentation
// files (the "Software"), to deal in the Software without
// restriction, including without limitation the rights to use,
// copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the
// Software is furnished to do so, subject to the following
// conditions:
//
// The above copyright notice and this permission notice shall be
// included in all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
// EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES
// OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
// NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT
// HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
// WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR
// OTHER DEALINGS IN THE SOFTWARE.

enum EmojiData {
    static let text = """
    😀 grinning|grinning face|smile,happy
    😃 smiley|grinning face with big eyes|happy,joy,haha
    😄 smile|grinning face with smiling eyes|happy,joy,laugh,pleased
    😁 grin|beaming face with smiling eyes|
    😆 laughing,satisfied|grinning squinting face|happy,haha
    😅 sweat_smile|grinning face with sweat|hot
    🤣 rofl|rolling on the floor laughing|lol,laughing
    😂 joy|face with tears of joy|tears
    🙂 slightly_smiling_face|slightly smiling face|
    🙃 upside_down_face|upside-down face|
    🫠 melting_face|melting face|sarcasm,dread
    😉 wink|winking face|flirt
    😊 blush|smiling face with smiling eyes|proud
    😇 innocent|smiling face with halo|angel
    🥰 smiling_face_with_three_hearts|smiling face with hearts|love
    😍 heart_eyes|smiling face with heart-eyes|love,crush
    🤩 star_struck|star-struck|eyes
    😘 kissing_heart|face blowing a kiss|flirt
    😗 kissing|kissing face|
    ☺️ relaxed|smiling face|blush,pleased
    😚 kissing_closed_eyes|kissing face with closed eyes|
    😙 kissing_smiling_eyes|kissing face with smiling eyes|
    🥲 smiling_face_with_tear|smiling face with tear|
    😋 yum|face savoring food|tongue,lick
    😛 stuck_out_tongue|face with tongue|
    😜 stuck_out_tongue_winking_eye|winking face with tongue|prank,silly
    🤪 zany_face|zany face|goofy,wacky
    😝 stuck_out_tongue_closed_eyes|squinting face with tongue|prank
    🤑 money_mouth_face|money-mouth face|rich
    🤗 hugs|smiling face with open hands|
    🤭 hand_over_mouth|face with hand over mouth|quiet,whoops
    🫢 face_with_open_eyes_and_hand_over_mouth|face with open eyes and hand over mouth|gasp,shock
    🫣 face_with_peeking_eye|face with peeking eye|
    🤫 shushing_face|shushing face|silence,quiet
    🤔 thinking|thinking face|
    🫡 saluting_face|saluting face|respect
    🤐 zipper_mouth_face|zipper-mouth face|silence,hush
    🤨 raised_eyebrow|face with raised eyebrow|suspicious
    😐 neutral_face|neutral face|meh
    😑 expressionless|expressionless face|
    😶 no_mouth|face without mouth|mute,silence
    🫥 dotted_line_face|dotted line face|invisible
    😶‍🌫️ face_in_clouds|face in clouds|
    😏 smirk|smirking face|smug
    😒 unamused|unamused face|meh
    🙄 roll_eyes|face with rolling eyes|
    😬 grimacing|grimacing face|
    😮‍💨 face_exhaling|face exhaling|
    🤥 lying_face|lying face|liar
    🫨 shaking_face|shaking face|shock
    😌 relieved|relieved face|whew
    😔 pensive|pensive face|
    😪 sleepy|sleepy face|tired
    🤤 drooling_face|drooling face|
    😴 sleeping|sleeping face|zzz
    😷 mask|face with medical mask|sick,ill
    🤒 face_with_thermometer|face with thermometer|sick
    🤕 face_with_head_bandage|face with head-bandage|hurt
    🤢 nauseated_face|nauseated face|sick,barf,disgusted
    🤮 vomiting_face|face vomiting|barf,sick
    🤧 sneezing_face|sneezing face|achoo,sick
    🥵 hot_face|hot face|heat,sweating
    🥶 cold_face|cold face|freezing,ice
    🥴 woozy_face|woozy face|groggy
    😵 dizzy_face|face with crossed-out eyes|
    😵‍💫 face_with_spiral_eyes|face with spiral eyes|
    🤯 exploding_head|exploding head|mind,blown
    🤠 cowboy_hat_face|cowboy hat face|
    🥳 partying_face|partying face|celebration,birthday
    🥸 disguised_face|disguised face|
    😎 sunglasses|smiling face with sunglasses|cool
    🤓 nerd_face|nerd face|geek,glasses
    🧐 monocle_face|face with monocle|
    😕 confused|confused face|
    🫤 face_with_diagonal_mouth|face with diagonal mouth|confused
    😟 worried|worried face|nervous
    🙁 slightly_frowning_face|slightly frowning face|
    ☹️ frowning_face|frowning face|
    😮 open_mouth|face with open mouth|surprise,impressed,wow
    😯 hushed|hushed face|silence,speechless
    😲 astonished|astonished face|amazed,gasp
    😳 flushed|flushed face|
    🥺 pleading_face|pleading face|puppy,eyes
    🥹 face_holding_back_tears|face holding back tears|tears,gratitude
    😦 frowning|frowning face with open mouth|
    😧 anguished|anguished face|stunned
    😨 fearful|fearful face|scared,shocked,oops
    😰 cold_sweat|anxious face with sweat|nervous
    😥 disappointed_relieved|sad but relieved face|phew,sweat,nervous
    😢 cry|crying face|sad,tear
    😭 sob|loudly crying face|sad,cry,bawling
    😱 scream|face screaming in fear|horror,shocked
    😖 confounded|confounded face|
    😣 persevere|persevering face|struggling
    😞 disappointed|disappointed face|sad
    😓 sweat|downcast face with sweat|
    😩 weary|weary face|tired
    😫 tired_face|tired face|upset,whine
    🥱 yawning_face|yawning face|
    😤 triumph|face with steam from nose|smug
    😡 rage,pout|enraged face|angry
    😠 angry|angry face|mad,annoyed
    🤬 cursing_face|face with symbols on mouth|foul
    😈 smiling_imp|smiling face with horns|devil,evil,horns
    👿 imp|angry face with horns|angry,devil,evil,horns
    💀 skull|skull|dead,danger,poison
    ☠️ skull_and_crossbones|skull and crossbones|danger,pirate
    💩 hankey,poop,shit|pile of poo|crap
    🤡 clown_face|clown face|
    👹 japanese_ogre|ogre|monster
    👺 japanese_goblin|goblin|
    👻 ghost|ghost|halloween
    👽 alien|alien|ufo
    👾 space_invader|alien monster|game,retro
    🤖 robot|robot|
    😺 smiley_cat|grinning cat|
    😸 smile_cat|grinning cat with smiling eyes|
    😹 joy_cat|cat with tears of joy|
    😻 heart_eyes_cat|smiling cat with heart-eyes|
    😼 smirk_cat|cat with wry smile|
    😽 kissing_cat|kissing cat|
    🙀 scream_cat|weary cat|horror
    😿 crying_cat_face|crying cat|sad,tear
    😾 pouting_cat|pouting cat|
    🙈 see_no_evil|see-no-evil monkey|monkey,blind,ignore
    🙉 hear_no_evil|hear-no-evil monkey|monkey,deaf
    🙊 speak_no_evil|speak-no-evil monkey|monkey,mute,hush
    💌 love_letter|love letter|email,envelope
    💘 cupid|heart with arrow|love,heart
    💝 gift_heart|heart with ribbon|chocolates
    💖 sparkling_heart|sparkling heart|
    💗 heartpulse|growing heart|
    💓 heartbeat|beating heart|
    💞 revolving_hearts|revolving hearts|
    💕 two_hearts|two hearts|
    💟 heart_decoration|heart decoration|
    ❣️ heavy_heart_exclamation|heart exclamation|
    💔 broken_heart|broken heart|
    ❤️‍🔥 heart_on_fire|heart on fire|
    ❤️‍🩹 mending_heart|mending heart|
    ❤️ heart|red heart|love
    🩷 pink_heart|pink heart|
    🧡 orange_heart|orange heart|
    💛 yellow_heart|yellow heart|
    💚 green_heart|green heart|
    💙 blue_heart|blue heart|
    🩵 light_blue_heart|light blue heart|
    💜 purple_heart|purple heart|
    🤎 brown_heart|brown heart|
    🖤 black_heart|black heart|
    🩶 grey_heart|grey heart|
    🤍 white_heart|white heart|
    💋 kiss|kiss mark|lipstick
    💯 100|hundred points|score,perfect
    💢 anger|anger symbol|angry
    💥 boom,collision|collision|explode
    💫 dizzy|dizzy|star
    💦 sweat_drops|sweat droplets|water,workout
    💨 dash|dashing away|wind,blow,fast
    🕳️ hole|hole|
    💬 speech_balloon|speech balloon|comment
    👁️‍🗨️ eye_speech_bubble|eye in speech bubble|
    🗨️ left_speech_bubble|left speech bubble|
    🗯️ right_anger_bubble|right anger bubble|
    💭 thought_balloon|thought balloon|thinking
    💤 zzz|zzz|sleeping
    👋 wave|waving hand|goodbye
    🤚 raised_back_of_hand|raised back of hand|
    🖐️ raised_hand_with_fingers_splayed|hand with fingers splayed|
    ✋ hand,raised_hand|raised hand|highfive,stop
    🖖 vulcan_salute|vulcan salute|prosper,spock
    🫱 rightwards_hand|rightwards hand|
    🫲 leftwards_hand|leftwards hand|
    🫳 palm_down_hand|palm down hand|
    🫴 palm_up_hand|palm up hand|
    🫷 leftwards_pushing_hand|leftwards pushing hand|
    🫸 rightwards_pushing_hand|rightwards pushing hand|
    👌 ok_hand|ok hand|
    🤌 pinched_fingers|pinched fingers|
    🤏 pinching_hand|pinching hand|
    ✌️ v|victory hand|victory,peace
    🤞 crossed_fingers|crossed fingers|luck,hopeful
    🫰 hand_with_index_finger_and_thumb_crossed|hand with index finger and thumb crossed|
    🤟 love_you_gesture|love-you gesture|
    🤘 metal|sign of the horns|
    🤙 call_me_hand|call me hand|
    👈 point_left|backhand index pointing left|
    👉 point_right|backhand index pointing right|
    👆 point_up_2|backhand index pointing up|
    🖕 middle_finger,fu|middle finger|
    👇 point_down|backhand index pointing down|
    ☝️ point_up|index pointing up|
    🫵 index_pointing_at_the_viewer|index pointing at the viewer|
    👍 +1,thumbsup|thumbs up|approve,ok
    👎 -1,thumbsdown|thumbs down|disapprove,bury
    ✊ fist_raised,fist|raised fist|power
    👊 fist_oncoming,facepunch,punch|oncoming fist|attack
    🤛 fist_left|left-facing fist|
    🤜 fist_right|right-facing fist|
    👏 clap|clapping hands|praise,applause
    🙌 raised_hands|raising hands|hooray
    🫶 heart_hands|heart hands|love
    👐 open_hands|open hands|
    🤲 palms_up_together|palms up together|
    🤝 handshake|handshake|deal
    🙏 pray|folded hands|please,hope,wish
    ✍️ writing_hand|writing hand|
    💅 nail_care|nail polish|beauty,manicure
    🤳 selfie|selfie|
    💪 muscle|flexed biceps|flex,bicep,strong,workout
    🦾 mechanical_arm|mechanical arm|
    🦿 mechanical_leg|mechanical leg|
    🦵 leg|leg|
    🦶 foot|foot|
    👂 ear|ear|hear,sound,listen
    🦻 ear_with_hearing_aid|ear with hearing aid|
    👃 nose|nose|smell
    🧠 brain|brain|
    🫀 anatomical_heart|anatomical heart|
    🫁 lungs|lungs|
    🦷 tooth|tooth|
    🦴 bone|bone|
    👀 eyes|eyes|look,see,watch
    👁️ eye|eye|
    👅 tongue|tongue|taste
    👄 lips|mouth|kiss
    🫦 biting_lip|biting lip|
    👶 baby|baby|child,newborn
    🧒 child|child|
    👦 boy|boy|child
    👧 girl|girl|child
    🧑 adult|person|
    👱 blond_haired_person|person: blond hair|
    👨 man|man|mustache,father,dad
    🧔 bearded_person|person: beard|
    🧔‍♂️ man_beard|man: beard|
    🧔‍♀️ woman_beard|woman: beard|
    👨‍🦰 red_haired_man|man: red hair|
    👨‍🦱 curly_haired_man|man: curly hair|
    👨‍🦳 white_haired_man|man: white hair|
    👨‍🦲 bald_man|man: bald|
    👩 woman|woman|girls
    👩‍🦰 red_haired_woman|woman: red hair|
    🧑‍🦰 person_red_hair|person: red hair|
    👩‍🦱 curly_haired_woman|woman: curly hair|
    🧑‍🦱 person_curly_hair|person: curly hair|
    👩‍🦳 white_haired_woman|woman: white hair|
    🧑‍🦳 person_white_hair|person: white hair|
    👩‍🦲 bald_woman|woman: bald|
    🧑‍🦲 person_bald|person: bald|
    👱‍♀️ blond_haired_woman,blonde_woman|woman: blond hair|
    👱‍♂️ blond_haired_man|man: blond hair|
    🧓 older_adult|older person|
    👴 older_man|old man|
    👵 older_woman|old woman|
    🙍 frowning_person|person frowning|
    🙍‍♂️ frowning_man|man frowning|
    🙍‍♀️ frowning_woman|woman frowning|
    🙎 pouting_face|person pouting|
    🙎‍♂️ pouting_man|man pouting|
    🙎‍♀️ pouting_woman|woman pouting|
    🙅 no_good|person gesturing no|stop,halt,denied
    🙅‍♂️ no_good_man,ng_man|man gesturing no|stop,halt,denied
    🙅‍♀️ no_good_woman,ng_woman|woman gesturing no|stop,halt,denied
    🙆 ok_person|person gesturing ok|
    🙆‍♂️ ok_man|man gesturing ok|
    🙆‍♀️ ok_woman|woman gesturing ok|
    💁 tipping_hand_person,information_desk_person|person tipping hand|
    💁‍♂️ tipping_hand_man,sassy_man|man tipping hand|information
    💁‍♀️ tipping_hand_woman,sassy_woman|woman tipping hand|information
    🙋 raising_hand|person raising hand|
    🙋‍♂️ raising_hand_man|man raising hand|
    🙋‍♀️ raising_hand_woman|woman raising hand|
    🧏 deaf_person|deaf person|
    🧏‍♂️ deaf_man|deaf man|
    🧏‍♀️ deaf_woman|deaf woman|
    🙇 bow|person bowing|respect,thanks
    🙇‍♂️ bowing_man|man bowing|respect,thanks
    🙇‍♀️ bowing_woman|woman bowing|respect,thanks
    🤦 facepalm|person facepalming|
    🤦‍♂️ man_facepalming|man facepalming|
    🤦‍♀️ woman_facepalming|woman facepalming|
    🤷 shrug|person shrugging|
    🤷‍♂️ man_shrugging|man shrugging|
    🤷‍♀️ woman_shrugging|woman shrugging|
    🧑‍⚕️ health_worker|health worker|
    👨‍⚕️ man_health_worker|man health worker|doctor,nurse
    👩‍⚕️ woman_health_worker|woman health worker|doctor,nurse
    🧑‍🎓 student|student|
    👨‍🎓 man_student|man student|graduation
    👩‍🎓 woman_student|woman student|graduation
    🧑‍🏫 teacher|teacher|
    👨‍🏫 man_teacher|man teacher|school,professor
    👩‍🏫 woman_teacher|woman teacher|school,professor
    🧑‍⚖️ judge|judge|
    👨‍⚖️ man_judge|man judge|justice
    👩‍⚖️ woman_judge|woman judge|justice
    🧑‍🌾 farmer|farmer|
    👨‍🌾 man_farmer|man farmer|
    👩‍🌾 woman_farmer|woman farmer|
    🧑‍🍳 cook|cook|
    👨‍🍳 man_cook|man cook|chef
    👩‍🍳 woman_cook|woman cook|chef
    🧑‍🔧 mechanic|mechanic|
    👨‍🔧 man_mechanic|man mechanic|
    👩‍🔧 woman_mechanic|woman mechanic|
    🧑‍🏭 factory_worker|factory worker|
    👨‍🏭 man_factory_worker|man factory worker|
    👩‍🏭 woman_factory_worker|woman factory worker|
    🧑‍💼 office_worker|office worker|
    👨‍💼 man_office_worker|man office worker|business
    👩‍💼 woman_office_worker|woman office worker|business
    🧑‍🔬 scientist|scientist|
    👨‍🔬 man_scientist|man scientist|research
    👩‍🔬 woman_scientist|woman scientist|research
    🧑‍💻 technologist|technologist|
    👨‍💻 man_technologist|man technologist|coder
    👩‍💻 woman_technologist|woman technologist|coder
    🧑‍🎤 singer|singer|
    👨‍🎤 man_singer|man singer|rockstar
    👩‍🎤 woman_singer|woman singer|rockstar
    🧑‍🎨 artist|artist|
    👨‍🎨 man_artist|man artist|painter
    👩‍🎨 woman_artist|woman artist|painter
    🧑‍✈️ pilot|pilot|
    👨‍✈️ man_pilot|man pilot|
    👩‍✈️ woman_pilot|woman pilot|
    🧑‍🚀 astronaut|astronaut|
    👨‍🚀 man_astronaut|man astronaut|space
    👩‍🚀 woman_astronaut|woman astronaut|space
    🧑‍🚒 firefighter|firefighter|
    👨‍🚒 man_firefighter|man firefighter|
    👩‍🚒 woman_firefighter|woman firefighter|
    👮 police_officer,cop|police officer|law
    👮‍♂️ policeman|man police officer|law,cop
    👮‍♀️ policewoman|woman police officer|law,cop
    🕵️ detective|detective|sleuth
    🕵️‍♂️ male_detective|man detective|sleuth
    🕵️‍♀️ female_detective|woman detective|sleuth
    💂 guard|guard|
    💂‍♂️ guardsman|man guard|
    💂‍♀️ guardswoman|woman guard|
    🥷 ninja|ninja|
    👷 construction_worker|construction worker|helmet
    👷‍♂️ construction_worker_man|man construction worker|helmet
    👷‍♀️ construction_worker_woman|woman construction worker|helmet
    🫅 person_with_crown|person with crown|
    🤴 prince|prince|crown,royal
    👸 princess|princess|crown,royal
    👳 person_with_turban|person wearing turban|
    👳‍♂️ man_with_turban|man wearing turban|
    👳‍♀️ woman_with_turban|woman wearing turban|
    👲 man_with_gua_pi_mao|person with skullcap|
    🧕 woman_with_headscarf|woman with headscarf|hijab
    🤵 person_in_tuxedo|person in tuxedo|groom,marriage,wedding
    🤵‍♂️ man_in_tuxedo|man in tuxedo|
    🤵‍♀️ woman_in_tuxedo|woman in tuxedo|
    👰 person_with_veil|person with veil|marriage,wedding
    👰‍♂️ man_with_veil|man with veil|
    👰‍♀️ woman_with_veil,bride_with_veil|woman with veil|
    🤰 pregnant_woman|pregnant woman|
    🫃 pregnant_man|pregnant man|
    🫄 pregnant_person|pregnant person|
    🤱 breast_feeding|breast-feeding|nursing
    👩‍🍼 woman_feeding_baby|woman feeding baby|
    👨‍🍼 man_feeding_baby|man feeding baby|
    🧑‍🍼 person_feeding_baby|person feeding baby|
    👼 angel|baby angel|
    🎅 santa|santa claus|christmas
    🤶 mrs_claus|mrs. claus|santa
    🧑‍🎄 mx_claus|mx claus|
    🦸 superhero|superhero|
    🦸‍♂️ superhero_man|man superhero|
    🦸‍♀️ superhero_woman|woman superhero|
    🦹 supervillain|supervillain|
    🦹‍♂️ supervillain_man|man supervillain|
    🦹‍♀️ supervillain_woman|woman supervillain|
    🧙 mage|mage|wizard
    🧙‍♂️ mage_man|man mage|wizard
    🧙‍♀️ mage_woman|woman mage|wizard
    🧚 fairy|fairy|
    🧚‍♂️ fairy_man|man fairy|
    🧚‍♀️ fairy_woman|woman fairy|
    🧛 vampire|vampire|
    🧛‍♂️ vampire_man|man vampire|
    🧛‍♀️ vampire_woman|woman vampire|
    🧜 merperson|merperson|
    🧜‍♂️ merman|merman|
    🧜‍♀️ mermaid|mermaid|
    🧝 elf|elf|
    🧝‍♂️ elf_man|man elf|
    🧝‍♀️ elf_woman|woman elf|
    🧞 genie|genie|
    🧞‍♂️ genie_man|man genie|
    🧞‍♀️ genie_woman|woman genie|
    🧟 zombie|zombie|
    🧟‍♂️ zombie_man|man zombie|
    🧟‍♀️ zombie_woman|woman zombie|
    🧌 troll|troll|
    💆 massage|person getting massage|spa
    💆‍♂️ massage_man|man getting massage|spa
    💆‍♀️ massage_woman|woman getting massage|spa
    💇 haircut|person getting haircut|beauty
    💇‍♂️ haircut_man|man getting haircut|
    💇‍♀️ haircut_woman|woman getting haircut|
    🚶 walking|person walking|
    🚶‍♂️ walking_man|man walking|
    🚶‍♀️ walking_woman|woman walking|
    🧍 standing_person|person standing|
    🧍‍♂️ standing_man|man standing|
    🧍‍♀️ standing_woman|woman standing|
    🧎 kneeling_person|person kneeling|
    🧎‍♂️ kneeling_man|man kneeling|
    🧎‍♀️ kneeling_woman|woman kneeling|
    🧑‍🦯 person_with_probing_cane|person with white cane|
    👨‍🦯 man_with_probing_cane|man with white cane|
    👩‍🦯 woman_with_probing_cane|woman with white cane|
    🧑‍🦼 person_in_motorized_wheelchair|person in motorized wheelchair|
    👨‍🦼 man_in_motorized_wheelchair|man in motorized wheelchair|
    👩‍🦼 woman_in_motorized_wheelchair|woman in motorized wheelchair|
    🧑‍🦽 person_in_manual_wheelchair|person in manual wheelchair|
    👨‍🦽 man_in_manual_wheelchair|man in manual wheelchair|
    👩‍🦽 woman_in_manual_wheelchair|woman in manual wheelchair|
    🏃 runner,running|person running|exercise,workout,marathon
    🏃‍♂️ running_man|man running|exercise,workout,marathon
    🏃‍♀️ running_woman|woman running|exercise,workout,marathon
    💃 woman_dancing,dancer|woman dancing|dress
    🕺 man_dancing|man dancing|dancer
    🕴️ business_suit_levitating|person in suit levitating|
    👯 dancers|people with bunny ears|bunny
    👯‍♂️ dancing_men|men with bunny ears|bunny
    👯‍♀️ dancing_women|women with bunny ears|bunny
    🧖 sauna_person|person in steamy room|steamy
    🧖‍♂️ sauna_man|man in steamy room|steamy
    🧖‍♀️ sauna_woman|woman in steamy room|steamy
    🧗 climbing|person climbing|bouldering
    🧗‍♂️ climbing_man|man climbing|bouldering
    🧗‍♀️ climbing_woman|woman climbing|bouldering
    🤺 person_fencing|person fencing|
    🏇 horse_racing|horse racing|
    ⛷️ skier|skier|
    🏂 snowboarder|snowboarder|
    🏌️ golfing|person golfing|
    🏌️‍♂️ golfing_man|man golfing|
    🏌️‍♀️ golfing_woman|woman golfing|
    🏄 surfer|person surfing|
    🏄‍♂️ surfing_man|man surfing|
    🏄‍♀️ surfing_woman|woman surfing|
    🚣 rowboat|person rowing boat|
    🚣‍♂️ rowing_man|man rowing boat|
    🚣‍♀️ rowing_woman|woman rowing boat|
    🏊 swimmer|person swimming|
    🏊‍♂️ swimming_man|man swimming|
    🏊‍♀️ swimming_woman|woman swimming|
    ⛹️ bouncing_ball_person|person bouncing ball|basketball
    ⛹️‍♂️ bouncing_ball_man,basketball_man|man bouncing ball|
    ⛹️‍♀️ bouncing_ball_woman,basketball_woman|woman bouncing ball|
    🏋️ weight_lifting|person lifting weights|gym,workout
    🏋️‍♂️ weight_lifting_man|man lifting weights|gym,workout
    🏋️‍♀️ weight_lifting_woman|woman lifting weights|gym,workout
    🚴 bicyclist|person biking|
    🚴‍♂️ biking_man|man biking|
    🚴‍♀️ biking_woman|woman biking|
    🚵 mountain_bicyclist|person mountain biking|
    🚵‍♂️ mountain_biking_man|man mountain biking|
    🚵‍♀️ mountain_biking_woman|woman mountain biking|
    🤸 cartwheeling|person cartwheeling|
    🤸‍♂️ man_cartwheeling|man cartwheeling|
    🤸‍♀️ woman_cartwheeling|woman cartwheeling|
    🤼 wrestling|people wrestling|
    🤼‍♂️ men_wrestling|men wrestling|
    🤼‍♀️ women_wrestling|women wrestling|
    🤽 water_polo|person playing water polo|
    🤽‍♂️ man_playing_water_polo|man playing water polo|
    🤽‍♀️ woman_playing_water_polo|woman playing water polo|
    🤾 handball_person|person playing handball|
    🤾‍♂️ man_playing_handball|man playing handball|
    🤾‍♀️ woman_playing_handball|woman playing handball|
    🤹 juggling_person|person juggling|
    🤹‍♂️ man_juggling|man juggling|
    🤹‍♀️ woman_juggling|woman juggling|
    🧘 lotus_position|person in lotus position|meditation
    🧘‍♂️ lotus_position_man|man in lotus position|meditation
    🧘‍♀️ lotus_position_woman|woman in lotus position|meditation
    🛀 bath|person taking bath|shower
    🛌 sleeping_bed|person in bed|
    🧑‍🤝‍🧑 people_holding_hands|people holding hands|couple,date
    👭 two_women_holding_hands|women holding hands|couple,date
    👫 couple|woman and man holding hands|date
    👬 two_men_holding_hands|men holding hands|couple,date
    💏 couplekiss|kiss|
    👩‍❤️‍💋‍👨 couplekiss_man_woman|kiss: woman, man|
    👨‍❤️‍💋‍👨 couplekiss_man_man|kiss: man, man|
    👩‍❤️‍💋‍👩 couplekiss_woman_woman|kiss: woman, woman|
    💑 couple_with_heart|couple with heart|
    👩‍❤️‍👨 couple_with_heart_woman_man|couple with heart: woman, man|
    👨‍❤️‍👨 couple_with_heart_man_man|couple with heart: man, man|
    👩‍❤️‍👩 couple_with_heart_woman_woman|couple with heart: woman, woman|
    👪 family|family|home,parents,child
    👨‍👩‍👦 family_man_woman_boy|family: man, woman, boy|
    👨‍👩‍👧 family_man_woman_girl|family: man, woman, girl|
    👨‍👩‍👧‍👦 family_man_woman_girl_boy|family: man, woman, girl, boy|
    👨‍👩‍👦‍👦 family_man_woman_boy_boy|family: man, woman, boy, boy|
    👨‍👩‍👧‍👧 family_man_woman_girl_girl|family: man, woman, girl, girl|
    👨‍👨‍👦 family_man_man_boy|family: man, man, boy|
    👨‍👨‍👧 family_man_man_girl|family: man, man, girl|
    👨‍👨‍👧‍👦 family_man_man_girl_boy|family: man, man, girl, boy|
    👨‍👨‍👦‍👦 family_man_man_boy_boy|family: man, man, boy, boy|
    👨‍👨‍👧‍👧 family_man_man_girl_girl|family: man, man, girl, girl|
    👩‍👩‍👦 family_woman_woman_boy|family: woman, woman, boy|
    👩‍👩‍👧 family_woman_woman_girl|family: woman, woman, girl|
    👩‍👩‍👧‍👦 family_woman_woman_girl_boy|family: woman, woman, girl, boy|
    👩‍👩‍👦‍👦 family_woman_woman_boy_boy|family: woman, woman, boy, boy|
    👩‍👩‍👧‍👧 family_woman_woman_girl_girl|family: woman, woman, girl, girl|
    👨‍👦 family_man_boy|family: man, boy|
    👨‍👦‍👦 family_man_boy_boy|family: man, boy, boy|
    👨‍👧 family_man_girl|family: man, girl|
    👨‍👧‍👦 family_man_girl_boy|family: man, girl, boy|
    👨‍👧‍👧 family_man_girl_girl|family: man, girl, girl|
    👩‍👦 family_woman_boy|family: woman, boy|
    👩‍👦‍👦 family_woman_boy_boy|family: woman, boy, boy|
    👩‍👧 family_woman_girl|family: woman, girl|
    👩‍👧‍👦 family_woman_girl_boy|family: woman, girl, boy|
    👩‍👧‍👧 family_woman_girl_girl|family: woman, girl, girl|
    🗣️ speaking_head|speaking head|
    👤 bust_in_silhouette|bust in silhouette|user
    👥 busts_in_silhouette|busts in silhouette|users,group,team
    🫂 people_hugging|people hugging|
    👣 footprints|footprints|feet,tracks
    🐵 monkey_face|monkey face|
    🐒 monkey|monkey|
    🦍 gorilla|gorilla|
    🦧 orangutan|orangutan|
    🐶 dog|dog face|pet
    🐕 dog2|dog|
    🦮 guide_dog|guide dog|
    🐕‍🦺 service_dog|service dog|
    🐩 poodle|poodle|dog
    🐺 wolf|wolf|
    🦊 fox_face|fox|
    🦝 raccoon|raccoon|
    🐱 cat|cat face|pet
    🐈 cat2|cat|
    🐈‍⬛ black_cat|black cat|
    🦁 lion|lion|
    🐯 tiger|tiger face|
    🐅 tiger2|tiger|
    🐆 leopard|leopard|
    🐴 horse|horse face|
    🫎 moose|moose|canada
    🫏 donkey|donkey|mule
    🐎 racehorse|horse|speed
    🦄 unicorn|unicorn|
    🦓 zebra|zebra|
    🦌 deer|deer|
    🦬 bison|bison|
    🐮 cow|cow face|
    🐂 ox|ox|
    🐃 water_buffalo|water buffalo|
    🐄 cow2|cow|
    🐷 pig|pig face|
    🐖 pig2|pig|
    🐗 boar|boar|
    🐽 pig_nose|pig nose|
    🐏 ram|ram|
    🐑 sheep|ewe|
    🐐 goat|goat|
    🐪 dromedary_camel|camel|desert
    🐫 camel|two-hump camel|
    🦙 llama|llama|
    🦒 giraffe|giraffe|
    🐘 elephant|elephant|
    🦣 mammoth|mammoth|
    🦏 rhinoceros|rhinoceros|
    🦛 hippopotamus|hippopotamus|
    🐭 mouse|mouse face|
    🐁 mouse2|mouse|
    🐀 rat|rat|
    🐹 hamster|hamster|pet
    🐰 rabbit|rabbit face|bunny
    🐇 rabbit2|rabbit|
    🐿️ chipmunk|chipmunk|
    🦫 beaver|beaver|
    🦔 hedgehog|hedgehog|
    🦇 bat|bat|
    🐻 bear|bear|
    🐻‍❄️ polar_bear|polar bear|
    🐨 koala|koala|
    🐼 panda_face|panda|
    🦥 sloth|sloth|
    🦦 otter|otter|
    🦨 skunk|skunk|
    🦘 kangaroo|kangaroo|
    🦡 badger|badger|
    🐾 feet,paw_prints|paw prints|
    🦃 turkey|turkey|thanksgiving
    🐔 chicken|chicken|
    🐓 rooster|rooster|
    🐣 hatching_chick|hatching chick|
    🐤 baby_chick|baby chick|
    🐥 hatched_chick|front-facing baby chick|
    🐦 bird|bird|
    🐧 penguin|penguin|
    🕊️ dove|dove|peace
    🦅 eagle|eagle|
    🦆 duck|duck|
    🦢 swan|swan|
    🦉 owl|owl|
    🦤 dodo|dodo|
    🪶 feather|feather|
    🦩 flamingo|flamingo|
    🦚 peacock|peacock|
    🦜 parrot|parrot|
    🪽 wing|wing|fly
    🐦‍⬛ black_bird|black bird|
    🪿 goose|goose|honk
    🐸 frog|frog|
    🐊 crocodile|crocodile|
    🐢 turtle|turtle|slow
    🦎 lizard|lizard|
    🐍 snake|snake|
    🐲 dragon_face|dragon face|
    🐉 dragon|dragon|
    🦕 sauropod|sauropod|dinosaur
    🦖 t-rex|t-rex|dinosaur
    🐳 whale|spouting whale|sea
    🐋 whale2|whale|
    🐬 dolphin,flipper|dolphin|
    🦭 seal|seal|
    🐟 fish|fish|
    🐠 tropical_fish|tropical fish|
    🐡 blowfish|blowfish|
    🦈 shark|shark|
    🐙 octopus|octopus|
    🐚 shell|spiral shell|sea,beach
    🪸 coral|coral|
    🪼 jellyfish|jellyfish|
    🐌 snail|snail|slow
    🦋 butterfly|butterfly|
    🐛 bug|bug|
    🐜 ant|ant|
    🐝 bee,honeybee|honeybee|
    🪲 beetle|beetle|
    🐞 lady_beetle|lady beetle|bug
    🦗 cricket|cricket|
    🪳 cockroach|cockroach|
    🕷️ spider|spider|
    🕸️ spider_web|spider web|
    🦂 scorpion|scorpion|
    🦟 mosquito|mosquito|
    🪰 fly|fly|
    🪱 worm|worm|
    🦠 microbe|microbe|germ
    💐 bouquet|bouquet|flowers
    🌸 cherry_blossom|cherry blossom|flower,spring
    💮 white_flower|white flower|
    🪷 lotus|lotus|
    🏵️ rosette|rosette|
    🌹 rose|rose|flower
    🥀 wilted_flower|wilted flower|
    🌺 hibiscus|hibiscus|
    🌻 sunflower|sunflower|
    🌼 blossom|blossom|
    🌷 tulip|tulip|flower
    🪻 hyacinth|hyacinth|
    🌱 seedling|seedling|plant
    🪴 potted_plant|potted plant|
    🌲 evergreen_tree|evergreen tree|wood
    🌳 deciduous_tree|deciduous tree|wood
    🌴 palm_tree|palm tree|
    🌵 cactus|cactus|
    🌾 ear_of_rice|sheaf of rice|
    🌿 herb|herb|
    ☘️ shamrock|shamrock|
    🍀 four_leaf_clover|four leaf clover|luck
    🍁 maple_leaf|maple leaf|canada
    🍂 fallen_leaf|fallen leaf|autumn
    🍃 leaves|leaf fluttering in wind|leaf
    🪹 empty_nest|empty nest|
    🪺 nest_with_eggs|nest with eggs|
    🍄 mushroom|mushroom|fungus
    🍇 grapes|grapes|
    🍈 melon|melon|
    🍉 watermelon|watermelon|
    🍊 tangerine,orange,mandarin|tangerine|
    🍋 lemon|lemon|
    🍌 banana|banana|fruit
    🍍 pineapple|pineapple|
    🥭 mango|mango|
    🍎 apple|red apple|
    🍏 green_apple|green apple|fruit
    🍐 pear|pear|
    🍑 peach|peach|
    🍒 cherries|cherries|fruit
    🍓 strawberry|strawberry|fruit
    🫐 blueberries|blueberries|
    🥝 kiwi_fruit|kiwi fruit|
    🍅 tomato|tomato|
    🫒 olive|olive|
    🥥 coconut|coconut|
    🥑 avocado|avocado|
    🍆 eggplant|eggplant|aubergine
    🥔 potato|potato|
    🥕 carrot|carrot|
    🌽 corn|ear of corn|
    🌶️ hot_pepper|hot pepper|spicy
    🫑 bell_pepper|bell pepper|
    🥒 cucumber|cucumber|
    🥬 leafy_green|leafy green|
    🥦 broccoli|broccoli|
    🧄 garlic|garlic|
    🧅 onion|onion|
    🥜 peanuts|peanuts|
    🫘 beans|beans|
    🌰 chestnut|chestnut|
    🫚 ginger_root|ginger root|
    🫛 pea_pod|pea pod|
    🍞 bread|bread|toast
    🥐 croissant|croissant|
    🥖 baguette_bread|baguette bread|
    🫓 flatbread|flatbread|
    🥨 pretzel|pretzel|
    🥯 bagel|bagel|
    🥞 pancakes|pancakes|
    🧇 waffle|waffle|
    🧀 cheese|cheese wedge|
    🍖 meat_on_bone|meat on bone|
    🍗 poultry_leg|poultry leg|meat,chicken
    🥩 cut_of_meat|cut of meat|
    🥓 bacon|bacon|
    🍔 hamburger|hamburger|burger
    🍟 fries|french fries|
    🍕 pizza|pizza|
    🌭 hotdog|hot dog|
    🥪 sandwich|sandwich|
    🌮 taco|taco|
    🌯 burrito|burrito|
    🫔 tamale|tamale|
    🥙 stuffed_flatbread|stuffed flatbread|
    🧆 falafel|falafel|
    🥚 egg|egg|
    🍳 fried_egg|cooking|breakfast
    🥘 shallow_pan_of_food|shallow pan of food|paella,curry
    🍲 stew|pot of food|
    🫕 fondue|fondue|
    🥣 bowl_with_spoon|bowl with spoon|
    🥗 green_salad|green salad|
    🍿 popcorn|popcorn|
    🧈 butter|butter|
    🧂 salt|salt|
    🥫 canned_food|canned food|
    🍱 bento|bento box|
    🍘 rice_cracker|rice cracker|
    🍙 rice_ball|rice ball|
    🍚 rice|cooked rice|
    🍛 curry|curry rice|
    🍜 ramen|steaming bowl|noodle
    🍝 spaghetti|spaghetti|pasta
    🍠 sweet_potato|roasted sweet potato|
    🍢 oden|oden|
    🍣 sushi|sushi|
    🍤 fried_shrimp|fried shrimp|tempura
    🍥 fish_cake|fish cake with swirl|
    🥮 moon_cake|moon cake|
    🍡 dango|dango|
    🥟 dumpling|dumpling|
    🥠 fortune_cookie|fortune cookie|
    🥡 takeout_box|takeout box|
    🦀 crab|crab|
    🦞 lobster|lobster|
    🦐 shrimp|shrimp|
    🦑 squid|squid|
    🦪 oyster|oyster|
    🍦 icecream|soft ice cream|
    🍧 shaved_ice|shaved ice|
    🍨 ice_cream|ice cream|
    🍩 doughnut|doughnut|
    🍪 cookie|cookie|
    🎂 birthday|birthday cake|party
    🍰 cake|shortcake|dessert
    🧁 cupcake|cupcake|
    🥧 pie|pie|
    🍫 chocolate_bar|chocolate bar|
    🍬 candy|candy|sweet
    🍭 lollipop|lollipop|
    🍮 custard|custard|
    🍯 honey_pot|honey pot|
    🍼 baby_bottle|baby bottle|milk
    🥛 milk_glass|glass of milk|
    ☕ coffee|hot beverage|cafe,espresso
    🫖 teapot|teapot|
    🍵 tea|teacup without handle|green,breakfast
    🍶 sake|sake|
    🍾 champagne|bottle with popping cork|bottle,bubbly,celebration
    🍷 wine_glass|wine glass|
    🍸 cocktail|cocktail glass|drink
    🍹 tropical_drink|tropical drink|summer,vacation
    🍺 beer|beer mug|drink
    🍻 beers|clinking beer mugs|drinks
    🥂 clinking_glasses|clinking glasses|cheers,toast
    🥃 tumbler_glass|tumbler glass|whisky
    🫗 pouring_liquid|pouring liquid|
    🥤 cup_with_straw|cup with straw|
    🧋 bubble_tea|bubble tea|
    🧃 beverage_box|beverage box|
    🧉 mate|mate|
    🧊 ice_cube|ice|
    🥢 chopsticks|chopsticks|
    🍽️ plate_with_cutlery|fork and knife with plate|dining,dinner
    🍴 fork_and_knife|fork and knife|cutlery
    🥄 spoon|spoon|
    🔪 hocho,knife|kitchen knife|cut,chop
    🫙 jar|jar|
    🏺 amphora|amphora|
    🌍 earth_africa|globe showing europe-africa|globe,world,international
    🌎 earth_americas|globe showing americas|globe,world,international
    🌏 earth_asia|globe showing asia-australia|globe,world,international
    🌐 globe_with_meridians|globe with meridians|world,global,international
    🗺️ world_map|world map|travel
    🗾 japan|map of japan|
    🧭 compass|compass|
    🏔️ mountain_snow|snow-capped mountain|
    ⛰️ mountain|mountain|
    🌋 volcano|volcano|
    🗻 mount_fuji|mount fuji|
    🏕️ camping|camping|
    🏖️ beach_umbrella|beach with umbrella|
    🏜️ desert|desert|
    🏝️ desert_island|desert island|
    🏞️ national_park|national park|
    🏟️ stadium|stadium|
    🏛️ classical_building|classical building|
    🏗️ building_construction|building construction|
    🧱 bricks|brick|
    🪨 rock|rock|
    🪵 wood|wood|
    🛖 hut|hut|
    🏘️ houses|houses|
    🏚️ derelict_house|derelict house|
    🏠 house|house|
    🏡 house_with_garden|house with garden|
    🏢 office|office building|
    🏣 post_office|japanese post office|
    🏤 european_post_office|post office|
    🏥 hospital|hospital|
    🏦 bank|bank|
    🏨 hotel|hotel|
    🏩 love_hotel|love hotel|
    🏪 convenience_store|convenience store|
    🏫 school|school|
    🏬 department_store|department store|
    🏭 factory|factory|
    🏯 japanese_castle|japanese castle|
    🏰 european_castle|castle|
    💒 wedding|wedding|marriage
    🗼 tokyo_tower|tokyo tower|
    🗽 statue_of_liberty|statue of liberty|
    ⛪ church|church|
    🕌 mosque|mosque|
    🛕 hindu_temple|hindu temple|
    🕍 synagogue|synagogue|
    ⛩️ shinto_shrine|shinto shrine|
    🕋 kaaba|kaaba|
    ⛲ fountain|fountain|
    ⛺ tent|tent|camping
    🌁 foggy|foggy|karl
    🌃 night_with_stars|night with stars|
    🏙️ cityscape|cityscape|skyline
    🌄 sunrise_over_mountains|sunrise over mountains|
    🌅 sunrise|sunrise|
    🌆 city_sunset|cityscape at dusk|
    🌇 city_sunrise|sunset|
    🌉 bridge_at_night|bridge at night|
    ♨️ hotsprings|hot springs|
    🎠 carousel_horse|carousel horse|
    🛝 playground_slide|playground slide|
    🎡 ferris_wheel|ferris wheel|
    🎢 roller_coaster|roller coaster|
    💈 barber|barber pole|
    🎪 circus_tent|circus tent|
    🚂 steam_locomotive|locomotive|train
    🚃 railway_car|railway car|
    🚄 bullettrain_side|high-speed train|train
    🚅 bullettrain_front|bullet train|train
    🚆 train2|train|
    🚇 metro|metro|
    🚈 light_rail|light rail|
    🚉 station|station|
    🚊 tram|tram|
    🚝 monorail|monorail|
    🚞 mountain_railway|mountain railway|
    🚋 train|tram car|
    🚌 bus|bus|
    🚍 oncoming_bus|oncoming bus|
    🚎 trolleybus|trolleybus|
    🚐 minibus|minibus|
    🚑 ambulance|ambulance|
    🚒 fire_engine|fire engine|
    🚓 police_car|police car|
    🚔 oncoming_police_car|oncoming police car|
    🚕 taxi|taxi|
    🚖 oncoming_taxi|oncoming taxi|
    🚗 car,red_car|automobile|
    🚘 oncoming_automobile|oncoming automobile|
    🚙 blue_car|sport utility vehicle|
    🛻 pickup_truck|pickup truck|
    🚚 truck|delivery truck|
    🚛 articulated_lorry|articulated lorry|
    🚜 tractor|tractor|
    🏎️ racing_car|racing car|
    🏍️ motorcycle|motorcycle|
    🛵 motor_scooter|motor scooter|
    🦽 manual_wheelchair|manual wheelchair|
    🦼 motorized_wheelchair|motorized wheelchair|
    🛺 auto_rickshaw|auto rickshaw|
    🚲 bike|bicycle|bicycle
    🛴 kick_scooter|kick scooter|
    🛹 skateboard|skateboard|
    🛼 roller_skate|roller skate|
    🚏 busstop|bus stop|
    🛣️ motorway|motorway|
    🛤️ railway_track|railway track|
    🛢️ oil_drum|oil drum|
    ⛽ fuelpump|fuel pump|
    🛞 wheel|wheel|
    🚨 rotating_light|police car light|911,emergency
    🚥 traffic_light|horizontal traffic light|
    🚦 vertical_traffic_light|vertical traffic light|semaphore
    🛑 stop_sign|stop sign|
    🚧 construction|construction|wip
    ⚓ anchor|anchor|ship
    🛟 ring_buoy|ring buoy|life preserver
    ⛵ boat,sailboat|sailboat|
    🛶 canoe|canoe|
    🚤 speedboat|speedboat|ship
    🛳️ passenger_ship|passenger ship|cruise
    ⛴️ ferry|ferry|
    🛥️ motor_boat|motor boat|
    🚢 ship|ship|
    ✈️ airplane|airplane|flight
    🛩️ small_airplane|small airplane|flight
    🛫 flight_departure|airplane departure|
    🛬 flight_arrival|airplane arrival|
    🪂 parachute|parachute|
    💺 seat|seat|
    🚁 helicopter|helicopter|
    🚟 suspension_railway|suspension railway|
    🚠 mountain_cableway|mountain cableway|
    🚡 aerial_tramway|aerial tramway|
    🛰️ artificial_satellite|satellite|orbit,space
    🚀 rocket|rocket|ship,launch
    🛸 flying_saucer|flying saucer|ufo
    🛎️ bellhop_bell|bellhop bell|
    🧳 luggage|luggage|
    ⌛ hourglass|hourglass done|time
    ⏳ hourglass_flowing_sand|hourglass not done|time
    ⌚ watch|watch|time
    ⏰ alarm_clock|alarm clock|morning
    ⏱️ stopwatch|stopwatch|
    ⏲️ timer_clock|timer clock|
    🕰️ mantelpiece_clock|mantelpiece clock|
    🕛 clock12|twelve o’clock|
    🕧 clock1230|twelve-thirty|
    🕐 clock1|one o’clock|
    🕜 clock130|one-thirty|
    🕑 clock2|two o’clock|
    🕝 clock230|two-thirty|
    🕒 clock3|three o’clock|
    🕞 clock330|three-thirty|
    🕓 clock4|four o’clock|
    🕟 clock430|four-thirty|
    🕔 clock5|five o’clock|
    🕠 clock530|five-thirty|
    🕕 clock6|six o’clock|
    🕡 clock630|six-thirty|
    🕖 clock7|seven o’clock|
    🕢 clock730|seven-thirty|
    🕗 clock8|eight o’clock|
    🕣 clock830|eight-thirty|
    🕘 clock9|nine o’clock|
    🕤 clock930|nine-thirty|
    🕙 clock10|ten o’clock|
    🕥 clock1030|ten-thirty|
    🕚 clock11|eleven o’clock|
    🕦 clock1130|eleven-thirty|
    🌑 new_moon|new moon|
    🌒 waxing_crescent_moon|waxing crescent moon|
    🌓 first_quarter_moon|first quarter moon|
    🌔 moon,waxing_gibbous_moon|waxing gibbous moon|
    🌕 full_moon|full moon|
    🌖 waning_gibbous_moon|waning gibbous moon|
    🌗 last_quarter_moon|last quarter moon|
    🌘 waning_crescent_moon|waning crescent moon|
    🌙 crescent_moon|crescent moon|night
    🌚 new_moon_with_face|new moon face|
    🌛 first_quarter_moon_with_face|first quarter moon face|
    🌜 last_quarter_moon_with_face|last quarter moon face|
    🌡️ thermometer|thermometer|
    ☀️ sunny|sun|weather
    🌝 full_moon_with_face|full moon face|
    🌞 sun_with_face|sun with face|summer
    🪐 ringed_planet|ringed planet|
    ⭐ star|star|
    🌟 star2|glowing star|
    🌠 stars|shooting star|
    🌌 milky_way|milky way|
    ☁️ cloud|cloud|
    ⛅ partly_sunny|sun behind cloud|weather,cloud
    ⛈️ cloud_with_lightning_and_rain|cloud with lightning and rain|
    🌤️ sun_behind_small_cloud|sun behind small cloud|
    🌥️ sun_behind_large_cloud|sun behind large cloud|
    🌦️ sun_behind_rain_cloud|sun behind rain cloud|
    🌧️ cloud_with_rain|cloud with rain|
    🌨️ cloud_with_snow|cloud with snow|
    🌩️ cloud_with_lightning|cloud with lightning|
    🌪️ tornado|tornado|
    🌫️ fog|fog|
    🌬️ wind_face|wind face|
    🌀 cyclone|cyclone|swirl
    🌈 rainbow|rainbow|
    🌂 closed_umbrella|closed umbrella|weather,rain
    ☂️ open_umbrella|umbrella|
    ☔ umbrella|umbrella with rain drops|rain,weather
    ⛱️ parasol_on_ground|umbrella on ground|beach_umbrella
    ⚡ zap|high voltage|lightning,thunder
    ❄️ snowflake|snowflake|winter,cold,weather
    ☃️ snowman_with_snow|snowman|winter,christmas
    ⛄ snowman|snowman without snow|winter
    ☄️ comet|comet|
    🔥 fire|fire|burn
    💧 droplet|droplet|water
    🌊 ocean|water wave|sea
    🎃 jack_o_lantern|jack-o-lantern|halloween
    🎄 christmas_tree|christmas tree|
    🎆 fireworks|fireworks|festival,celebration
    🎇 sparkler|sparkler|
    🧨 firecracker|firecracker|
    ✨ sparkles|sparkles|shiny
    🎈 balloon|balloon|party,birthday
    🎉 tada|party popper|hooray,party
    🎊 confetti_ball|confetti ball|
    🎋 tanabata_tree|tanabata tree|
    🎍 bamboo|pine decoration|
    🎎 dolls|japanese dolls|
    🎏 flags|carp streamer|
    🎐 wind_chime|wind chime|
    🎑 rice_scene|moon viewing ceremony|
    🧧 red_envelope|red envelope|
    🎀 ribbon|ribbon|
    🎁 gift|wrapped gift|present,birthday,christmas
    🎗️ reminder_ribbon|reminder ribbon|
    🎟️ tickets|admission tickets|
    🎫 ticket|ticket|
    🎖️ medal_military|military medal|
    🏆 trophy|trophy|award,contest,winner
    🏅 medal_sports|sports medal|gold,winner
    🥇 1st_place_medal|1st place medal|gold
    🥈 2nd_place_medal|2nd place medal|silver
    🥉 3rd_place_medal|3rd place medal|bronze
    ⚽ soccer|soccer ball|sports
    ⚾ baseball|baseball|sports
    🥎 softball|softball|
    🏀 basketball|basketball|sports
    🏐 volleyball|volleyball|
    🏈 football|american football|sports
    🏉 rugby_football|rugby football|
    🎾 tennis|tennis|sports
    🥏 flying_disc|flying disc|
    🎳 bowling|bowling|
    🏏 cricket_game|cricket game|
    🏑 field_hockey|field hockey|
    🏒 ice_hockey|ice hockey|
    🥍 lacrosse|lacrosse|
    🏓 ping_pong|ping pong|
    🏸 badminton|badminton|
    🥊 boxing_glove|boxing glove|
    🥋 martial_arts_uniform|martial arts uniform|
    🥅 goal_net|goal net|
    ⛳ golf|flag in hole|
    ⛸️ ice_skate|ice skate|skating
    🎣 fishing_pole_and_fish|fishing pole|
    🤿 diving_mask|diving mask|
    🎽 running_shirt_with_sash|running shirt|marathon
    🎿 ski|skis|
    🛷 sled|sled|
    🥌 curling_stone|curling stone|
    🎯 dart|bullseye|target
    🪀 yo_yo|yo-yo|
    🪁 kite|kite|
    🔫 gun|water pistol|shoot,weapon
    🎱 8ball|pool 8 ball|pool,billiards
    🔮 crystal_ball|crystal ball|fortune
    🪄 magic_wand|magic wand|
    🎮 video_game|video game|play,controller,console
    🕹️ joystick|joystick|
    🎰 slot_machine|slot machine|
    🎲 game_die|game die|dice,gambling
    🧩 jigsaw|puzzle piece|
    🧸 teddy_bear|teddy bear|
    🪅 pinata|piñata|
    🪩 mirror_ball|mirror ball|disco,party
    🪆 nesting_dolls|nesting dolls|
    ♠️ spades|spade suit|
    ♥️ hearts|heart suit|
    ♦️ diamonds|diamond suit|
    ♣️ clubs|club suit|
    ♟️ chess_pawn|chess pawn|
    🃏 black_joker|joker|
    🀄 mahjong|mahjong red dragon|
    🎴 flower_playing_cards|flower playing cards|
    🎭 performing_arts|performing arts|theater,drama
    🖼️ framed_picture|framed picture|
    🎨 art|artist palette|design,paint
    🧵 thread|thread|
    🪡 sewing_needle|sewing needle|
    🧶 yarn|yarn|
    🪢 knot|knot|
    👓 eyeglasses|glasses|glasses
    🕶️ dark_sunglasses|sunglasses|
    🥽 goggles|goggles|
    🥼 lab_coat|lab coat|
    🦺 safety_vest|safety vest|
    👔 necktie|necktie|shirt,formal
    👕 shirt,tshirt|t-shirt|
    👖 jeans|jeans|pants
    🧣 scarf|scarf|
    🧤 gloves|gloves|
    🧥 coat|coat|
    🧦 socks|socks|
    👗 dress|dress|
    👘 kimono|kimono|
    🥻 sari|sari|
    🩱 one_piece_swimsuit|one-piece swimsuit|
    🩲 swim_brief|briefs|
    🩳 shorts|shorts|
    👙 bikini|bikini|beach
    👚 womans_clothes|woman’s clothes|
    🪭 folding_hand_fan|folding hand fan|sensu
    👛 purse|purse|
    👜 handbag|handbag|bag
    👝 pouch|clutch bag|bag
    🛍️ shopping|shopping bags|bags
    🎒 school_satchel|backpack|
    🩴 thong_sandal|thong sandal|
    👞 mans_shoe,shoe|man’s shoe|
    👟 athletic_shoe|running shoe|sneaker,sport,running
    🥾 hiking_boot|hiking boot|
    🥿 flat_shoe|flat shoe|
    👠 high_heel|high-heeled shoe|shoe
    👡 sandal|woman’s sandal|shoe
    🩰 ballet_shoes|ballet shoes|
    👢 boot|woman’s boot|
    🪮 hair_pick|hair pick|
    👑 crown|crown|king,queen,royal
    👒 womans_hat|woman’s hat|
    🎩 tophat|top hat|hat,classy
    🎓 mortar_board|graduation cap|education,college,university,graduation
    🧢 billed_cap|billed cap|
    🪖 military_helmet|military helmet|
    ⛑️ rescue_worker_helmet|rescue worker’s helmet|
    📿 prayer_beads|prayer beads|
    💄 lipstick|lipstick|makeup
    💍 ring|ring|wedding,marriage,engaged
    💎 gem|gem stone|diamond
    🔇 mute|muted speaker|sound,volume
    🔈 speaker|speaker low volume|
    🔉 sound|speaker medium volume|volume
    🔊 loud_sound|speaker high volume|volume
    📢 loudspeaker|loudspeaker|announcement
    📣 mega|megaphone|
    📯 postal_horn|postal horn|
    🔔 bell|bell|sound,notification
    🔕 no_bell|bell with slash|volume,off
    🎼 musical_score|musical score|
    🎵 musical_note|musical note|
    🎶 notes|musical notes|music
    🎙️ studio_microphone|studio microphone|podcast
    🎚️ level_slider|level slider|
    🎛️ control_knobs|control knobs|
    🎤 microphone|microphone|sing
    🎧 headphones|headphone|music,earphones
    📻 radio|radio|podcast
    🎷 saxophone|saxophone|
    🪗 accordion|accordion|
    🎸 guitar|guitar|rock
    🎹 musical_keyboard|musical keyboard|piano
    🎺 trumpet|trumpet|
    🎻 violin|violin|
    🪕 banjo|banjo|
    🥁 drum|drum|
    🪘 long_drum|long drum|
    🪇 maracas|maracas|shaker
    🪈 flute|flute|recorder
    📱 iphone|mobile phone|smartphone,mobile
    📲 calling|mobile phone with arrow|call,incoming
    ☎️ phone,telephone|telephone|
    📞 telephone_receiver|telephone receiver|phone,call
    📟 pager|pager|
    📠 fax|fax machine|
    🔋 battery|battery|power
    🪫 low_battery|low battery|
    🔌 electric_plug|electric plug|
    💻 computer|laptop|desktop,screen
    🖥️ desktop_computer|desktop computer|
    🖨️ printer|printer|
    ⌨️ keyboard|keyboard|
    🖱️ computer_mouse|computer mouse|
    🖲️ trackball|trackball|
    💽 minidisc|computer disk|
    💾 floppy_disk|floppy disk|save
    💿 cd|optical disk|
    📀 dvd|dvd|
    🧮 abacus|abacus|
    🎥 movie_camera|movie camera|film,video
    🎞️ film_strip|film frames|
    📽️ film_projector|film projector|
    🎬 clapper|clapper board|film
    📺 tv|television|
    📷 camera|camera|photo
    📸 camera_flash|camera with flash|photo
    📹 video_camera|video camera|
    📼 vhs|videocassette|
    🔍 mag|magnifying glass tilted left|search,zoom
    🔎 mag_right|magnifying glass tilted right|
    🕯️ candle|candle|
    💡 bulb|light bulb|idea,light
    🔦 flashlight|flashlight|
    🏮 izakaya_lantern,lantern|red paper lantern|
    🪔 diya_lamp|diya lamp|
    📔 notebook_with_decorative_cover|notebook with decorative cover|
    📕 closed_book|closed book|
    📖 book,open_book|open book|
    📗 green_book|green book|
    📘 blue_book|blue book|
    📙 orange_book|orange book|
    📚 books|books|library
    📓 notebook|notebook|
    📒 ledger|ledger|
    📃 page_with_curl|page with curl|
    📜 scroll|scroll|document
    📄 page_facing_up|page facing up|document
    📰 newspaper|newspaper|press
    🗞️ newspaper_roll|rolled-up newspaper|press
    📑 bookmark_tabs|bookmark tabs|
    🔖 bookmark|bookmark|
    🏷️ label|label|tag
    💰 moneybag|money bag|dollar,cream
    🪙 coin|coin|
    💴 yen|yen banknote|
    💵 dollar|dollar banknote|money
    💶 euro|euro banknote|
    💷 pound|pound banknote|
    💸 money_with_wings|money with wings|dollar
    💳 credit_card|credit card|subscription
    🧾 receipt|receipt|
    💹 chart|chart increasing with yen|
    ✉️ envelope|envelope|letter,email
    📧 email,e-mail|e-mail|
    📨 incoming_envelope|incoming envelope|
    📩 envelope_with_arrow|envelope with arrow|
    📤 outbox_tray|outbox tray|
    📥 inbox_tray|inbox tray|
    📦 package|package|shipping
    📫 mailbox|closed mailbox with raised flag|
    📪 mailbox_closed|closed mailbox with lowered flag|
    📬 mailbox_with_mail|open mailbox with raised flag|
    📭 mailbox_with_no_mail|open mailbox with lowered flag|
    📮 postbox|postbox|
    🗳️ ballot_box|ballot box with ballot|
    ✏️ pencil2|pencil|
    ✒️ black_nib|black nib|
    🖋️ fountain_pen|fountain pen|
    🖊️ pen|pen|
    🖌️ paintbrush|paintbrush|
    🖍️ crayon|crayon|
    📝 memo,pencil|memo|document,note
    💼 briefcase|briefcase|business
    📁 file_folder|file folder|directory
    📂 open_file_folder|open file folder|
    🗂️ card_index_dividers|card index dividers|
    📅 date|calendar|calendar,schedule
    📆 calendar|tear-off calendar|schedule
    🗒️ spiral_notepad|spiral notepad|
    🗓️ spiral_calendar|spiral calendar|
    📇 card_index|card index|
    📈 chart_with_upwards_trend|chart increasing|graph,metrics
    📉 chart_with_downwards_trend|chart decreasing|graph,metrics
    📊 bar_chart|bar chart|stats,metrics
    📋 clipboard|clipboard|
    📌 pushpin|pushpin|location
    📍 round_pushpin|round pushpin|location
    📎 paperclip|paperclip|
    🖇️ paperclips|linked paperclips|
    📏 straight_ruler|straight ruler|
    📐 triangular_ruler|triangular ruler|
    ✂️ scissors|scissors|cut
    🗃️ card_file_box|card file box|
    🗄️ file_cabinet|file cabinet|
    🗑️ wastebasket|wastebasket|trash
    🔒 lock|locked|security,private
    🔓 unlock|unlocked|security
    🔏 lock_with_ink_pen|locked with pen|
    🔐 closed_lock_with_key|locked with key|security
    🔑 key|key|lock,password
    🗝️ old_key|old key|
    🔨 hammer|hammer|tool
    🪓 axe|axe|
    ⛏️ pick|pick|
    ⚒️ hammer_and_pick|hammer and pick|
    🛠️ hammer_and_wrench|hammer and wrench|
    🗡️ dagger|dagger|
    ⚔️ crossed_swords|crossed swords|
    💣 bomb|bomb|boom
    🪃 boomerang|boomerang|
    🏹 bow_and_arrow|bow and arrow|archery
    🛡️ shield|shield|
    🪚 carpentry_saw|carpentry saw|
    🔧 wrench|wrench|tool
    🪛 screwdriver|screwdriver|
    🔩 nut_and_bolt|nut and bolt|
    ⚙️ gear|gear|
    🗜️ clamp|clamp|
    ⚖️ balance_scale|balance scale|
    🦯 probing_cane|white cane|
    🔗 link|link|
    ⛓️ chains|chains|
    🪝 hook|hook|
    🧰 toolbox|toolbox|
    🧲 magnet|magnet|
    🪜 ladder|ladder|
    ⚗️ alembic|alembic|
    🧪 test_tube|test tube|
    🧫 petri_dish|petri dish|
    🧬 dna|dna|
    🔬 microscope|microscope|science,laboratory,investigate
    🔭 telescope|telescope|
    📡 satellite|satellite antenna|signal
    💉 syringe|syringe|health,hospital,needle
    🩸 drop_of_blood|drop of blood|
    💊 pill|pill|health,medicine
    🩹 adhesive_bandage|adhesive bandage|
    🩼 crutch|crutch|
    🩺 stethoscope|stethoscope|
    🩻 x_ray|x-ray|
    🚪 door|door|
    🛗 elevator|elevator|
    🪞 mirror|mirror|
    🪟 window|window|
    🛏️ bed|bed|
    🛋️ couch_and_lamp|couch and lamp|
    🪑 chair|chair|
    🚽 toilet|toilet|wc
    🪠 plunger|plunger|
    🚿 shower|shower|bath
    🛁 bathtub|bathtub|
    🪤 mouse_trap|mouse trap|
    🪒 razor|razor|
    🧴 lotion_bottle|lotion bottle|
    🧷 safety_pin|safety pin|
    🧹 broom|broom|
    🧺 basket|basket|
    🧻 roll_of_paper|roll of paper|toilet
    🪣 bucket|bucket|
    🧼 soap|soap|
    🫧 bubbles|bubbles|
    🪥 toothbrush|toothbrush|
    🧽 sponge|sponge|
    🧯 fire_extinguisher|fire extinguisher|
    🛒 shopping_cart|shopping cart|
    🚬 smoking|cigarette|cigarette
    ⚰️ coffin|coffin|funeral
    🪦 headstone|headstone|
    ⚱️ funeral_urn|funeral urn|
    🧿 nazar_amulet|nazar amulet|
    🪬 hamsa|hamsa|
    🗿 moyai|moai|stone
    🪧 placard|placard|
    🪪 identification_card|identification card|
    🏧 atm|atm sign|
    🚮 put_litter_in_its_place|litter in bin sign|
    🚰 potable_water|potable water|
    ♿ wheelchair|wheelchair symbol|accessibility
    🚹 mens|men’s room|
    🚺 womens|women’s room|
    🚻 restroom|restroom|toilet
    🚼 baby_symbol|baby symbol|
    🚾 wc|water closet|toilet,restroom
    🛂 passport_control|passport control|
    🛃 customs|customs|
    🛄 baggage_claim|baggage claim|airport
    🛅 left_luggage|left luggage|
    ⚠️ warning|warning|wip
    🚸 children_crossing|children crossing|
    ⛔ no_entry|no entry|limit
    🚫 no_entry_sign|prohibited|block,forbidden
    🚳 no_bicycles|no bicycles|
    🚭 no_smoking|no smoking|
    🚯 do_not_litter|no littering|
    🚱 non-potable_water|non-potable water|
    🚷 no_pedestrians|no pedestrians|
    📵 no_mobile_phones|no mobile phones|
    🔞 underage|no one under eighteen|
    ☢️ radioactive|radioactive|
    ☣️ biohazard|biohazard|
    ⬆️ arrow_up|up arrow|
    ↗️ arrow_upper_right|up-right arrow|
    ➡️ arrow_right|right arrow|
    ↘️ arrow_lower_right|down-right arrow|
    ⬇️ arrow_down|down arrow|
    ↙️ arrow_lower_left|down-left arrow|
    ⬅️ arrow_left|left arrow|
    ↖️ arrow_upper_left|up-left arrow|
    ↕️ arrow_up_down|up-down arrow|
    ↔️ left_right_arrow|left-right arrow|
    ↩️ leftwards_arrow_with_hook|right arrow curving left|return
    ↪️ arrow_right_hook|left arrow curving right|
    ⤴️ arrow_heading_up|right arrow curving up|
    ⤵️ arrow_heading_down|right arrow curving down|
    🔃 arrows_clockwise|clockwise vertical arrows|
    🔄 arrows_counterclockwise|counterclockwise arrows button|sync
    🔙 back|back arrow|
    🔚 end|end arrow|
    🔛 on|on! arrow|
    🔜 soon|soon arrow|
    🔝 top|top arrow|
    🛐 place_of_worship|place of worship|
    ⚛️ atom_symbol|atom symbol|
    🕉️ om|om|
    ✡️ star_of_david|star of david|
    ☸️ wheel_of_dharma|wheel of dharma|
    ☯️ yin_yang|yin yang|
    ✝️ latin_cross|latin cross|
    ☦️ orthodox_cross|orthodox cross|
    ☪️ star_and_crescent|star and crescent|
    ☮️ peace_symbol|peace symbol|
    🕎 menorah|menorah|
    🔯 six_pointed_star|dotted six-pointed star|
    🪯 khanda|khanda|
    ♈ aries|aries|
    ♉ taurus|taurus|
    ♊ gemini|gemini|
    ♋ cancer|cancer|
    ♌ leo|leo|
    ♍ virgo|virgo|
    ♎ libra|libra|
    ♏ scorpius|scorpio|
    ♐ sagittarius|sagittarius|
    ♑ capricorn|capricorn|
    ♒ aquarius|aquarius|
    ♓ pisces|pisces|
    ⛎ ophiuchus|ophiuchus|
    🔀 twisted_rightwards_arrows|shuffle tracks button|shuffle
    🔁 repeat|repeat button|loop
    🔂 repeat_one|repeat single button|
    ▶️ arrow_forward|play button|
    ⏩ fast_forward|fast-forward button|
    ⏭️ next_track_button|next track button|
    ⏯️ play_or_pause_button|play or pause button|
    ◀️ arrow_backward|reverse button|
    ⏪ rewind|fast reverse button|
    ⏮️ previous_track_button|last track button|
    🔼 arrow_up_small|upwards button|
    ⏫ arrow_double_up|fast up button|
    🔽 arrow_down_small|downwards button|
    ⏬ arrow_double_down|fast down button|
    ⏸️ pause_button|pause button|
    ⏹️ stop_button|stop button|
    ⏺️ record_button|record button|
    ⏏️ eject_button|eject button|
    🎦 cinema|cinema|film,movie
    🔅 low_brightness|dim button|
    🔆 high_brightness|bright button|
    📶 signal_strength|antenna bars|wifi
    🛜 wireless|wireless|wifi
    📳 vibration_mode|vibration mode|
    📴 mobile_phone_off|mobile phone off|mute,off
    ♀️ female_sign|female sign|
    ♂️ male_sign|male sign|
    ⚧️ transgender_symbol|transgender symbol|
    ✖️ heavy_multiplication_x|multiply|
    ➕ heavy_plus_sign|plus|
    ➖ heavy_minus_sign|minus|
    ➗ heavy_division_sign|divide|
    🟰 heavy_equals_sign|heavy equals sign|
    ♾️ infinity|infinity|
    ‼️ bangbang|double exclamation mark|
    ⁉️ interrobang|exclamation question mark|
    ❓ question|red question mark|confused
    ❔ grey_question|white question mark|
    ❕ grey_exclamation|white exclamation mark|
    ❗ exclamation,heavy_exclamation_mark|red exclamation mark|bang
    〰️ wavy_dash|wavy dash|
    💱 currency_exchange|currency exchange|
    💲 heavy_dollar_sign|heavy dollar sign|
    ⚕️ medical_symbol|medical symbol|
    ♻️ recycle|recycling symbol|environment,green
    ⚜️ fleur_de_lis|fleur-de-lis|
    🔱 trident|trident emblem|
    📛 name_badge|name badge|
    🔰 beginner|japanese symbol for beginner|
    ⭕ o|hollow red circle|
    ✅ white_check_mark|check mark button|
    ☑️ ballot_box_with_check|check box with check|
    ✔️ heavy_check_mark|check mark|
    ❌ x|cross mark|
    ❎ negative_squared_cross_mark|cross mark button|
    ➰ curly_loop|curly loop|
    ➿ loop|double curly loop|
    〽️ part_alternation_mark|part alternation mark|
    ✳️ eight_spoked_asterisk|eight-spoked asterisk|
    ✴️ eight_pointed_black_star|eight-pointed star|
    ❇️ sparkle|sparkle|
    ©️ copyright|copyright|
    ®️ registered|registered|
    ™️ tm|trade mark|trademark
    #️⃣ hash|keycap: #|number
    *️⃣ asterisk|keycap: *|
    0️⃣ zero|keycap: 0|
    1️⃣ one|keycap: 1|
    2️⃣ two|keycap: 2|
    3️⃣ three|keycap: 3|
    4️⃣ four|keycap: 4|
    5️⃣ five|keycap: 5|
    6️⃣ six|keycap: 6|
    7️⃣ seven|keycap: 7|
    8️⃣ eight|keycap: 8|
    9️⃣ nine|keycap: 9|
    🔟 keycap_ten|keycap: 10|
    🔠 capital_abcd|input latin uppercase|letters
    🔡 abcd|input latin lowercase|
    🔢 1234|input numbers|numbers
    🔣 symbols|input symbols|
    🔤 abc|input latin letters|alphabet
    🅰️ a|a button (blood type)|
    🆎 ab|ab button (blood type)|
    🅱️ b|b button (blood type)|
    🆑 cl|cl button|
    🆒 cool|cool button|
    🆓 free|free button|
    ℹ️ information_source|information|
    🆔 id|id button|
    Ⓜ️ m|circled m|
    🆕 new|new button|fresh
    🆖 ng|ng button|
    🅾️ o2|o button (blood type)|
    🆗 ok|ok button|yes
    🅿️ parking|p button|
    🆘 sos|sos button|help,emergency
    🆙 up|up! button|
    🆚 vs|vs button|
    🈁 koko|japanese “here” button|
    🈂️ sa|japanese “service charge” button|
    🈷️ u6708|japanese “monthly amount” button|
    🈶 u6709|japanese “not free of charge” button|
    🈯 u6307|japanese “reserved” button|
    🉐 ideograph_advantage|japanese “bargain” button|
    🈹 u5272|japanese “discount” button|
    🈚 u7121|japanese “free of charge” button|
    🈲 u7981|japanese “prohibited” button|
    🉑 accept|japanese “acceptable” button|
    🈸 u7533|japanese “application” button|
    🈴 u5408|japanese “passing grade” button|
    🈳 u7a7a|japanese “vacancy” button|
    ㊗️ congratulations|japanese “congratulations” button|
    ㊙️ secret|japanese “secret” button|
    🈺 u55b6|japanese “open for business” button|
    🈵 u6e80|japanese “no vacancy” button|
    🔴 red_circle|red circle|
    🟠 orange_circle|orange circle|
    🟡 yellow_circle|yellow circle|
    🟢 green_circle|green circle|
    🔵 large_blue_circle|blue circle|
    🟣 purple_circle|purple circle|
    🟤 brown_circle|brown circle|
    ⚫ black_circle|black circle|
    ⚪ white_circle|white circle|
    🟥 red_square|red square|
    🟧 orange_square|orange square|
    🟨 yellow_square|yellow square|
    🟩 green_square|green square|
    🟦 blue_square|blue square|
    🟪 purple_square|purple square|
    🟫 brown_square|brown square|
    ⬛ black_large_square|black large square|
    ⬜ white_large_square|white large square|
    ◼️ black_medium_square|black medium square|
    ◻️ white_medium_square|white medium square|
    ◾ black_medium_small_square|black medium-small square|
    ◽ white_medium_small_square|white medium-small square|
    ▪️ black_small_square|black small square|
    ▫️ white_small_square|white small square|
    🔶 large_orange_diamond|large orange diamond|
    🔷 large_blue_diamond|large blue diamond|
    🔸 small_orange_diamond|small orange diamond|
    🔹 small_blue_diamond|small blue diamond|
    🔺 small_red_triangle|red triangle pointed up|
    🔻 small_red_triangle_down|red triangle pointed down|
    💠 diamond_shape_with_a_dot_inside|diamond with a dot|
    🔘 radio_button|radio button|
    🔳 white_square_button|white square button|
    🔲 black_square_button|black square button|
    🏁 checkered_flag|chequered flag|milestone,finish
    🚩 triangular_flag_on_post|triangular flag|
    🎌 crossed_flags|crossed flags|
    🏴 black_flag|black flag|
    🏳️ white_flag|white flag|
    🏳️‍🌈 rainbow_flag|rainbow flag|pride
    🏳️‍⚧️ transgender_flag|transgender flag|
    🏴‍☠️ pirate_flag|pirate flag|
    🇦🇨 ascension_island|flag: ascension island|
    🇦🇩 andorra|flag: andorra|
    🇦🇪 united_arab_emirates|flag: united arab emirates|
    🇦🇫 afghanistan|flag: afghanistan|
    🇦🇬 antigua_barbuda|flag: antigua & barbuda|
    🇦🇮 anguilla|flag: anguilla|
    🇦🇱 albania|flag: albania|
    🇦🇲 armenia|flag: armenia|
    🇦🇴 angola|flag: angola|
    🇦🇶 antarctica|flag: antarctica|
    🇦🇷 argentina|flag: argentina|
    🇦🇸 american_samoa|flag: american samoa|
    🇦🇹 austria|flag: austria|
    🇦🇺 australia|flag: australia|
    🇦🇼 aruba|flag: aruba|
    🇦🇽 aland_islands|flag: åland islands|
    🇦🇿 azerbaijan|flag: azerbaijan|
    🇧🇦 bosnia_herzegovina|flag: bosnia & herzegovina|
    🇧🇧 barbados|flag: barbados|
    🇧🇩 bangladesh|flag: bangladesh|
    🇧🇪 belgium|flag: belgium|
    🇧🇫 burkina_faso|flag: burkina faso|
    🇧🇬 bulgaria|flag: bulgaria|
    🇧🇭 bahrain|flag: bahrain|
    🇧🇮 burundi|flag: burundi|
    🇧🇯 benin|flag: benin|
    🇧🇱 st_barthelemy|flag: st. barthélemy|
    🇧🇲 bermuda|flag: bermuda|
    🇧🇳 brunei|flag: brunei|
    🇧🇴 bolivia|flag: bolivia|
    🇧🇶 caribbean_netherlands|flag: caribbean netherlands|
    🇧🇷 brazil|flag: brazil|
    🇧🇸 bahamas|flag: bahamas|
    🇧🇹 bhutan|flag: bhutan|
    🇧🇻 bouvet_island|flag: bouvet island|
    🇧🇼 botswana|flag: botswana|
    🇧🇾 belarus|flag: belarus|
    🇧🇿 belize|flag: belize|
    🇨🇦 canada|flag: canada|
    🇨🇨 cocos_islands|flag: cocos (keeling) islands|keeling
    🇨🇩 congo_kinshasa|flag: congo - kinshasa|
    🇨🇫 central_african_republic|flag: central african republic|
    🇨🇬 congo_brazzaville|flag: congo - brazzaville|
    🇨🇭 switzerland|flag: switzerland|
    🇨🇮 cote_divoire|flag: côte d’ivoire|ivory
    🇨🇰 cook_islands|flag: cook islands|
    🇨🇱 chile|flag: chile|
    🇨🇲 cameroon|flag: cameroon|
    🇨🇳 cn|flag: china|china
    🇨🇴 colombia|flag: colombia|
    🇨🇵 clipperton_island|flag: clipperton island|
    🇨🇷 costa_rica|flag: costa rica|
    🇨🇺 cuba|flag: cuba|
    🇨🇻 cape_verde|flag: cape verde|
    🇨🇼 curacao|flag: curaçao|
    🇨🇽 christmas_island|flag: christmas island|
    🇨🇾 cyprus|flag: cyprus|
    🇨🇿 czech_republic|flag: czechia|
    🇩🇪 de|flag: germany|flag,germany
    🇩🇬 diego_garcia|flag: diego garcia|
    🇩🇯 djibouti|flag: djibouti|
    🇩🇰 denmark|flag: denmark|
    🇩🇲 dominica|flag: dominica|
    🇩🇴 dominican_republic|flag: dominican republic|
    🇩🇿 algeria|flag: algeria|
    🇪🇦 ceuta_melilla|flag: ceuta & melilla|
    🇪🇨 ecuador|flag: ecuador|
    🇪🇪 estonia|flag: estonia|
    🇪🇬 egypt|flag: egypt|
    🇪🇭 western_sahara|flag: western sahara|
    🇪🇷 eritrea|flag: eritrea|
    🇪🇸 es|flag: spain|spain
    🇪🇹 ethiopia|flag: ethiopia|
    🇪🇺 eu,european_union|flag: european union|
    🇫🇮 finland|flag: finland|
    🇫🇯 fiji|flag: fiji|
    🇫🇰 falkland_islands|flag: falkland islands|
    🇫🇲 micronesia|flag: micronesia|
    🇫🇴 faroe_islands|flag: faroe islands|
    🇫🇷 fr|flag: france|france,french
    🇬🇦 gabon|flag: gabon|
    🇬🇧 gb,uk|flag: united kingdom|flag,british
    🇬🇩 grenada|flag: grenada|
    🇬🇪 georgia|flag: georgia|
    🇬🇫 french_guiana|flag: french guiana|
    🇬🇬 guernsey|flag: guernsey|
    🇬🇭 ghana|flag: ghana|
    🇬🇮 gibraltar|flag: gibraltar|
    🇬🇱 greenland|flag: greenland|
    🇬🇲 gambia|flag: gambia|
    🇬🇳 guinea|flag: guinea|
    🇬🇵 guadeloupe|flag: guadeloupe|
    🇬🇶 equatorial_guinea|flag: equatorial guinea|
    🇬🇷 greece|flag: greece|
    🇬🇸 south_georgia_south_sandwich_islands|flag: south georgia & south sandwich islands|
    🇬🇹 guatemala|flag: guatemala|
    🇬🇺 guam|flag: guam|
    🇬🇼 guinea_bissau|flag: guinea-bissau|
    🇬🇾 guyana|flag: guyana|
    🇭🇰 hong_kong|flag: hong kong sar china|
    🇭🇲 heard_mcdonald_islands|flag: heard & mcdonald islands|
    🇭🇳 honduras|flag: honduras|
    🇭🇷 croatia|flag: croatia|
    🇭🇹 haiti|flag: haiti|
    🇭🇺 hungary|flag: hungary|
    🇮🇨 canary_islands|flag: canary islands|
    🇮🇩 indonesia|flag: indonesia|
    🇮🇪 ireland|flag: ireland|
    🇮🇱 israel|flag: israel|
    🇮🇲 isle_of_man|flag: isle of man|
    🇮🇳 india|flag: india|
    🇮🇴 british_indian_ocean_territory|flag: british indian ocean territory|
    🇮🇶 iraq|flag: iraq|
    🇮🇷 iran|flag: iran|
    🇮🇸 iceland|flag: iceland|
    🇮🇹 it|flag: italy|italy
    🇯🇪 jersey|flag: jersey|
    🇯🇲 jamaica|flag: jamaica|
    🇯🇴 jordan|flag: jordan|
    🇯🇵 jp|flag: japan|japan
    🇰🇪 kenya|flag: kenya|
    🇰🇬 kyrgyzstan|flag: kyrgyzstan|
    🇰🇭 cambodia|flag: cambodia|
    🇰🇮 kiribati|flag: kiribati|
    🇰🇲 comoros|flag: comoros|
    🇰🇳 st_kitts_nevis|flag: st. kitts & nevis|
    🇰🇵 north_korea|flag: north korea|
    🇰🇷 kr|flag: south korea|korea
    🇰🇼 kuwait|flag: kuwait|
    🇰🇾 cayman_islands|flag: cayman islands|
    🇰🇿 kazakhstan|flag: kazakhstan|
    🇱🇦 laos|flag: laos|
    🇱🇧 lebanon|flag: lebanon|
    🇱🇨 st_lucia|flag: st. lucia|
    🇱🇮 liechtenstein|flag: liechtenstein|
    🇱🇰 sri_lanka|flag: sri lanka|
    🇱🇷 liberia|flag: liberia|
    🇱🇸 lesotho|flag: lesotho|
    🇱🇹 lithuania|flag: lithuania|
    🇱🇺 luxembourg|flag: luxembourg|
    🇱🇻 latvia|flag: latvia|
    🇱🇾 libya|flag: libya|
    🇲🇦 morocco|flag: morocco|
    🇲🇨 monaco|flag: monaco|
    🇲🇩 moldova|flag: moldova|
    🇲🇪 montenegro|flag: montenegro|
    🇲🇫 st_martin|flag: st. martin|
    🇲🇬 madagascar|flag: madagascar|
    🇲🇭 marshall_islands|flag: marshall islands|
    🇲🇰 macedonia|flag: north macedonia|
    🇲🇱 mali|flag: mali|
    🇲🇲 myanmar|flag: myanmar (burma)|burma
    🇲🇳 mongolia|flag: mongolia|
    🇲🇴 macau|flag: macao sar china|
    🇲🇵 northern_mariana_islands|flag: northern mariana islands|
    🇲🇶 martinique|flag: martinique|
    🇲🇷 mauritania|flag: mauritania|
    🇲🇸 montserrat|flag: montserrat|
    🇲🇹 malta|flag: malta|
    🇲🇺 mauritius|flag: mauritius|
    🇲🇻 maldives|flag: maldives|
    🇲🇼 malawi|flag: malawi|
    🇲🇽 mexico|flag: mexico|
    🇲🇾 malaysia|flag: malaysia|
    🇲🇿 mozambique|flag: mozambique|
    🇳🇦 namibia|flag: namibia|
    🇳🇨 new_caledonia|flag: new caledonia|
    🇳🇪 niger|flag: niger|
    🇳🇫 norfolk_island|flag: norfolk island|
    🇳🇬 nigeria|flag: nigeria|
    🇳🇮 nicaragua|flag: nicaragua|
    🇳🇱 netherlands|flag: netherlands|
    🇳🇴 norway|flag: norway|
    🇳🇵 nepal|flag: nepal|
    🇳🇷 nauru|flag: nauru|
    🇳🇺 niue|flag: niue|
    🇳🇿 new_zealand|flag: new zealand|
    🇴🇲 oman|flag: oman|
    🇵🇦 panama|flag: panama|
    🇵🇪 peru|flag: peru|
    🇵🇫 french_polynesia|flag: french polynesia|
    🇵🇬 papua_new_guinea|flag: papua new guinea|
    🇵🇭 philippines|flag: philippines|
    🇵🇰 pakistan|flag: pakistan|
    🇵🇱 poland|flag: poland|
    🇵🇲 st_pierre_miquelon|flag: st. pierre & miquelon|
    🇵🇳 pitcairn_islands|flag: pitcairn islands|
    🇵🇷 puerto_rico|flag: puerto rico|
    🇵🇸 palestinian_territories|flag: palestinian territories|
    🇵🇹 portugal|flag: portugal|
    🇵🇼 palau|flag: palau|
    🇵🇾 paraguay|flag: paraguay|
    🇶🇦 qatar|flag: qatar|
    🇷🇪 reunion|flag: réunion|
    🇷🇴 romania|flag: romania|
    🇷🇸 serbia|flag: serbia|
    🇷🇺 ru|flag: russia|russia
    🇷🇼 rwanda|flag: rwanda|
    🇸🇦 saudi_arabia|flag: saudi arabia|
    🇸🇧 solomon_islands|flag: solomon islands|
    🇸🇨 seychelles|flag: seychelles|
    🇸🇩 sudan|flag: sudan|
    🇸🇪 sweden|flag: sweden|
    🇸🇬 singapore|flag: singapore|
    🇸🇭 st_helena|flag: st. helena|
    🇸🇮 slovenia|flag: slovenia|
    🇸🇯 svalbard_jan_mayen|flag: svalbard & jan mayen|
    🇸🇰 slovakia|flag: slovakia|
    🇸🇱 sierra_leone|flag: sierra leone|
    🇸🇲 san_marino|flag: san marino|
    🇸🇳 senegal|flag: senegal|
    🇸🇴 somalia|flag: somalia|
    🇸🇷 suriname|flag: suriname|
    🇸🇸 south_sudan|flag: south sudan|
    🇸🇹 sao_tome_principe|flag: são tomé & príncipe|
    🇸🇻 el_salvador|flag: el salvador|
    🇸🇽 sint_maarten|flag: sint maarten|
    🇸🇾 syria|flag: syria|
    🇸🇿 swaziland|flag: eswatini|
    🇹🇦 tristan_da_cunha|flag: tristan da cunha|
    🇹🇨 turks_caicos_islands|flag: turks & caicos islands|
    🇹🇩 chad|flag: chad|
    🇹🇫 french_southern_territories|flag: french southern territories|
    🇹🇬 togo|flag: togo|
    🇹🇭 thailand|flag: thailand|
    🇹🇯 tajikistan|flag: tajikistan|
    🇹🇰 tokelau|flag: tokelau|
    🇹🇱 timor_leste|flag: timor-leste|
    🇹🇲 turkmenistan|flag: turkmenistan|
    🇹🇳 tunisia|flag: tunisia|
    🇹🇴 tonga|flag: tonga|
    🇹🇷 tr|flag: turkey|turkey
    🇹🇹 trinidad_tobago|flag: trinidad & tobago|
    🇹🇻 tuvalu|flag: tuvalu|
    🇹🇼 taiwan|flag: taiwan|
    🇹🇿 tanzania|flag: tanzania|
    🇺🇦 ukraine|flag: ukraine|
    🇺🇬 uganda|flag: uganda|
    🇺🇲 us_outlying_islands|flag: u.s. outlying islands|
    🇺🇳 united_nations|flag: united nations|
    🇺🇸 us|flag: united states|flag,united,america
    🇺🇾 uruguay|flag: uruguay|
    🇺🇿 uzbekistan|flag: uzbekistan|
    🇻🇦 vatican_city|flag: vatican city|
    🇻🇨 st_vincent_grenadines|flag: st. vincent & grenadines|
    🇻🇪 venezuela|flag: venezuela|
    🇻🇬 british_virgin_islands|flag: british virgin islands|
    🇻🇮 us_virgin_islands|flag: u.s. virgin islands|
    🇻🇳 vietnam|flag: vietnam|
    🇻🇺 vanuatu|flag: vanuatu|
    🇼🇫 wallis_futuna|flag: wallis & futuna|
    🇼🇸 samoa|flag: samoa|
    🇽🇰 kosovo|flag: kosovo|
    🇾🇪 yemen|flag: yemen|
    🇾🇹 mayotte|flag: mayotte|
    🇿🇦 south_africa|flag: south africa|
    🇿🇲 zambia|flag: zambia|
    🇿🇼 zimbabwe|flag: zimbabwe|
    🏴󠁧󠁢󠁥󠁮󠁧󠁿 england|flag: england|
    🏴󠁧󠁢󠁳󠁣󠁴󠁿 scotland|flag: scotland|
    🏴󠁧󠁢󠁷󠁬󠁳󠁿 wales|flag: wales|
    """
}
