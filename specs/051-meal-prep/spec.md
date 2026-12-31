# Feature Specification: Meal prep (what to cook for what the athlete needs, a shopping list, and portions left)

**Feature Branch**: `claude/keen-bell-fec4o8`

**Feature ID**: `gympulse-meal-prep`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/082-meal-prep/spec.md)

**Depends on**: API spec 014 `gympulse-food-logging` (foods, food entries, day totals), 028 `gympulse-saved-meals` (saved meals, day headings), and 032 `gympulse-macro-calculator` (targets from the athlete's goal, the meal template engine), all shipped. Part 3 follows the pattern of specs 015 and 016 (a draft the athlete reviews; an in-house engine with a model-backed generator beside it).

**Created**: 2026-12-29

**Status**: Approved 2026-12-30. The owner chose scope "B" on 2026-12-29, then added two directions the same day (quoted under Input); answered Q4 on 2026-12-30 ("Both, use Claude for the drafts"); and confirmed the other defaults the same day ("defaults are fine"). Three parts, each useful alone, shipped in this order. Nothing is built yet. The wording for `docs/PRODUCT.md` below is not yet applied. Renumbered on 2026-12-30 after another change took this number and contract 1.30.0 on the default branch: part 1 is contract 1.31.0 and part 3 is 1.32.0.

**Input**: User description: "Lets research how to add a meal prep planning feature". After three scopes were set out, the owner answered "B" (batches of a saved meal, a shopping list, and "3 of 5 left"; no meals scheduled on days). Then: "But we also want to combine this with nutritional facts, like what does your body really need for what we are trying to accomplish. Which might overlap with some things", and: "Also ask yourself, how would asking this app be different from just asking normal Claude. We need to keep those two on par because if not whats the purpose".

## The three parts

| Part | What the athlete gets | What it needs from this service |
| --- | --- | --- |
| 1. The prep list | Batches of their saved meals to cook, what to buy for them, and portions left as they log | New: batches, the shopping list, logging a portion |
| 2. Prep against what I need | A day of the prep beside the daily target their goal gives, and a batch made straight from a meal of their calculated plan | Nothing new: the target and the calculated plan (spec 032) and part 1's read already carry every number |
| 3. Build my prep | The app proposes the batches: meals and portion sizes that fit the target, from foods the athlete eats, as a draft they change and accept | New: a prep draft and one request that accepts it |

## How this differs from asking Claude

The owner's test: the app must be worth opening instead of typing the same question into a chat assistant. Set side by side:

| | Asking a chat assistant | Parts 1 and 2 alone | With part 3 |
| --- | --- | --- | --- |
| Works out what the body needs for the goal | Yes, from numbers typed each time | Yes: the calculator (spec 032), from saved answers | Same |
| Proposes what to cook | Yes, with variety and cooking steps | **No.** The athlete builds every meal by hand | Yes, as a draft to change and accept |
| Takes a request in words ("no fish, 30 minutes, cheap") | Yes, and a conversation after it | No | One short request and "another draft"; no conversation |
| Food numbers | From memory: unchecked, and sums can be wrong | From USDA and product records, added up by the service | Same; a model never supplies a number |
| Shopping list | Yes, as text | Yes, added up from the batches, with ticks | Same |
| Knows the target, the foods, and the meals already saved | Only what is typed in | Yes | Yes |
| Logs a portion, counts what is left, remembers next week | No | Yes | Yes |

Parts 1 and 2 alone are below par on the one thing people ask a chat assistant for: "tell me what to cook". Part 3 closes that. What the app then does that a chat cannot is the rest of the table: checked numbers, the athlete's own target and foods without retyping, and the loop from plan to plate to what is left.

## Product rules this changes

Governing product rules: workspace `docs/PRODUCT.md`, section "Nutrition". That file is not part of this repository and was not available when this spec was drafted; the rules below are quoted from specs 014, 028, and 032, which cite it. This feature **changes product defaults explicitly** and needs the amendment under "Wording for `docs/PRODUCT.md`, once approved":

- "No meal plans or schedules" (specs 014 and 028) becomes: the athlete may keep a list of batches to cook. A batch has a number of portions and no day or time. Nothing is logged, scheduled, or reminded by the service.
- "No recipes ... portions of a cooked dish" (spec 028) becomes: a batch is a whole number of equal portions of a meal, and may carry a short note on how it is cooked. There are still no cooked weights, yields, or photos.
- "No grocery lists, shopping, carts, or retailer links; separate later spec" (spec 014) becomes: this is that spec for the list only. There are still no retailers, prices, carts, or store availability.
- "GymPulse never supplies or suggests meals", already narrowed by spec 032 to "a template the athlete asks for", becomes (part 3): GymPulse may propose a prep **when the athlete asks for it**, as a draft. Nothing is saved until the athlete accepts it.

Rules that stay: "Foods add up to the day" (a day's totals are still the sum of its entries, and nothing is logged ahead of time), "Trustworthy food data" (every food in a batch or a draft is a catalog food or the athlete's own, with its source), "Logging stays fast", the athlete's target is whatever they saved and never changes on its own, and "Not a diet product" (no scores, warnings, streaks, or reminders).

## Questions for the owner

The spec is written to these. Q4 was answered on 2026-12-30; the owner confirmed Q1 to Q3 and Q5 as written the same day ("defaults are fine").

| ID | Question | Drafting default, or the answer |
| --- | --- | --- |
| Q1 | Is a batch tied to a calendar week or a day? | No. The athlete has one prep list. A batch is on it from the moment it is added until its portions are gone or it is removed, so Sunday cooking for next week and portions that last into the week after need no rule. |
| Q2 | What is one portion? | The saved meal as it stands. A batch is "5 portions of Chicken and rice". Saved meals do not change shape, so apps built before this feature keep logging them correctly. |
| Q3 | Does the prep list sync between devices? | Yes: batches, cooked or not, and portions left are kept by the service. The ticks on the shopping list stay on the phone that made them. |
| Q4 | Who writes the draft in part 3: GymPulse's own rules, Claude, or both? | **Answered 2026-12-30: "Both, use Claude for the drafts."** Claude writes the draft: variety, a request in words, and cooking steps. The service picks every food from its catalog, works out every number, and brings each meal to its share of the target before anything is returned. The service's own engine writes the draft whenever Claude cannot (not configured, failing, too slow, or the athlete is past the day's limit), so asking always gets an answer. The provider receives the target and food choices, never identity, body numbers, or history, and each Claude-written draft costs money. |
| Q5 | Does "what the body needs" go beyond calories, protein, carbohydrate, and fat (fibre, vitamins, minerals, water)? | Not in this feature. The service stores only those four values for a food, so anything more is new food data and its own specification. Needs here are the athlete's daily target, which the calculator works out from their goal, body, and training days. |

## Clarifications

### Session 2026-12-29 (drafting defaults; the owner's direction fixes the rest)

Part 1:

- Q: Who makes a batch? → A: Only the athlete: from one of their own saved meals, or by accepting a draft they asked for (part 3). The service never adds or removes one on its own.
- Q: What does a batch remember about the meal? → A: Its name, heading, and foods with their servings and amounts, copied when the batch is added. Changing or deleting the saved meal afterwards changes no batch, as it changes no logged day. To pick up a changed meal, the athlete removes the batch and adds it again.
- Q: Does a batch store energy or macros? → A: No. Like a saved meal, the values shown for a portion are worked out from its foods' current facts on every read.
- Q: What states does a batch have? → A: To cook, then ready (cooked, with portions left), then finished (no portions left). The athlete marks it cooked; logging a portion takes one off.
- Q: What does logging a portion store? → A: One ordinary food entry per food in the batch, on the requested date, with each food's facts at that moment, exactly as logging the saved meal would. The entries carry no link to the batch.
- Q: Is the count allowed to block a log? → A: No. What was eaten matters more than the counter. A portion logged from a batch still to cook marks it cooked first; a portion logged when none are left is still logged and the count stays at zero.
- Q: What if the count is wrong? → A: The athlete sets the number left directly. That is also how an undo puts a portion back.
- Q: What is on the shopping list? → A: The foods of every batch still to cook, one line per food, each amount multiplied by the batch's portions and added up across batches. Marking a batch cooked takes its foods off.
- Q: Limits? → A: At most 20 batches that are not finished, and 1 to 30 portions in a batch. The read also returns the 10 most recently finished batches so the app can offer to prep the same again.
- Q: Future dates? → A: Unchanged. A portion is logged to today or an earlier day, never ahead.

Part 2:

- Q: Where does "what the body needs" come from? → A: The athlete's daily target. The calculator (spec 032) already works it out from their goal (fat loss, recomposition, maintenance, muscle gain), body, and weekly training, and saves it only when the athlete says so. This feature adds no second way to work out a need.
- Q: Does the service compare a prep with the target? → A: In part 2, no: the app sets one portion of each batch beside the target it already reads. In part 3 the draft carries what its meals give beside the target, because the service sized them to it.

Part 3:

- Q: What does the athlete ask with? → A: How many days to prep for (1 to 7), which of the four headings to prep (at least one), the foods they prefer and the exclusions the calculator already knows, and one optional short request in words. There is no chat.
- Q: What target is a draft built to? → A: The athlete's current daily target. Each prepped heading gets the share of the day the calculator's meal template gives that meal. A target without calories cannot be split, so the request is refused with a stable answer that names it and the app points to the calculator.
- Q: What is in a draft? → A: One meal per chosen heading (a name, foods with a serving and an amount for one portion, an optional short note on how to cook it), the number of portions (the days asked for), what one portion gives, what a day of the draft gives beside the daily target, the shopping list, and one or two plain sentences on why it looks this way.
- Q: Is a draft saved? → A: No. Asking is read-only and stores nothing about the athlete. Leaving the review discards it.
- Q: What does accepting do? → A: One request saves each meal of the draft, as the athlete left it after any changes, as a saved meal and adds a batch of it, to cook. All of it or none.
- Q: Can a model's numbers reach the athlete? → A: No. Whatever writes the draft, every food is resolved to a catalog food and every value is computed by the service from that food's facts. A draft whose meals do not land near their share of the target is corrected by the service or not returned.
- Q: What goes to a model provider? → A: The daily target, the days and headings asked for, the food preferences and exclusions, and the optional request. Never identity, email, weight, height, age, sex, history, logged food, or health data.
- Q: Who writes a draft? → A (owner, 2026-12-30): Claude, by default. The service's own engine is the second writer, used whenever Claude cannot answer, and the checker of every draft: it resolves foods, computes values, and sizes each meal to its share.
- Q: When Claude cannot write one (provider down or slow, not configured, the athlete is past the day's limit)? → A: The service's own engine writes the draft from the athlete's food choices, without the request in words, and the answer says so. A stable "unavailable" answer is left only for a request the engine cannot fill either. Parts 1 and 2 are untouched.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - List what I will cook (Priority: P1, part 1)

On Saturday the athlete adds two batches: 5 portions of "Chicken and rice" and 4 portions of "Overnight oats". Reading the prep list returns both as to cook, each with its foods, what one portion provides, and what the whole batch needs.

**Why this priority**: Nothing else exists until a batch does, and the list alone already answers "what am I cooking and how much".

**Independent Test**: With two saved meals, add a batch of each, read the prep list, and see both to cook with their portions, their foods as the meals held them, one portion's current energy and macros, and each food's amount for the whole batch.

**Acceptance Scenarios**:

1. **Given** a saved meal the athlete owns and a whole number of portions from 1 to 30, **When** they add a batch, **Then** it is stored as theirs, to cook, with the meal's name, heading, and foods as they are at that moment.
2. **Given** batches, **When** the athlete reads the prep list, **Then** each is returned with its name, state, portions, portions left, foods (food, serving, amount), the current energy and macros of one portion, and each food's amount for the whole batch; batches to cook come first, then ready ones, both oldest first.
3. **Given** no batches, **When** the athlete reads the prep list, **Then** empty lists are returned, never an error.
4. **Given** 20 batches that are not finished, **When** the athlete adds another, **Then** it is rejected with a stable limit error and nothing changes.
5. **Given** a retry with the same operation identity, **When** it arrives, **Then** the original batch is returned and no second batch exists.
6. **Given** the saved meal is later changed or deleted, **When** the prep list is read, **Then** the batch is unchanged.

---

### User Story 2 - See what to buy (Priority: P1, part 1)

Both batches use rolled oats and one uses chicken. The athlete reads what to buy and sees one line for oats with both batches' amounts added up, and one for chicken.

**Why this priority**: The list of what to buy is the planning payoff; without it the batch list is only a note.

**Independent Test**: Add two to-cook batches that share one food, read the prep list, and see one line per food with the sum of amount times portions across both; mark one batch cooked and see its share leave the list.

**Acceptance Scenarios**:

1. **Given** batches to cook, **When** the prep list is read, **Then** it carries one line per food across those batches, each with the food and the total weight needed (every item's weight times its amount times the batch's portions, added up), in a stable order.
2. **Given** every item of a food on the list uses the same serving, **When** the list is read, **Then** the line also says how many of that serving are needed.
3. **Given** a batch is marked cooked, finished, or removed, **When** the list is read, **Then** its foods are no longer counted.
4. **Given** no batches to cook, **When** the list is read, **Then** it is empty.

---

### User Story 3 - Cook, then log a portion (Priority: P1, part 1)

On Sunday the athlete marks "Chicken and rice" cooked: 5 of 5 left. On Monday they log one portion to today. Three food entries appear under Lunch, the day's totals rise by their sum, and the batch reads 4 of 5 left.

**Why this priority**: Logging a prepped portion in one request, with a count that stays right, is the daily use of the feature and what no chat assistant does.

**Independent Test**: Mark a batch of 5 cooked, log one portion to today, read the day's entries and the prep list, and see one entry per food with values equal to each food's facts times its serving and amount, totals equal to the sum of all entries, and 4 left; repeat the same request and see nothing change.

**Acceptance Scenarios**:

1. **Given** a batch to cook, **When** the athlete marks it cooked, **Then** it is ready with every portion left and its foods leave the shopping list.
2. **Given** a ready batch, **When** the athlete logs a portion to a date that is today or earlier, **Then** one food entry per food is stored on that date with the food's facts at that moment, in the batch's order, the day's totals equal the sum of the day's entries, and the batch has one portion fewer left, all in one step or not at all.
3. **Given** a retry with the same operation identity, **When** it arrives, **Then** the original answer is returned, nothing is logged twice, and the count does not move again.
4. **Given** a batch with a heading, **When** a portion is logged with no heading named, **Then** every entry carries the batch's heading; **When** the log names a heading, **Then** that one is used.
5. **Given** the last portion is logged, **When** the prep list is read, **Then** the batch is finished and listed with the recently finished ones.
6. **Given** a batch still to cook, **When** a portion is logged from it, **Then** it is marked cooked first and the portion is logged.
7. **Given** a batch with no portions left, **When** a portion is logged from it, **Then** the entries are stored and the count stays at zero.
8. **Given** one food cannot be logged (for example it no longer resolves), **When** a portion is logged, **Then** nothing is logged, the count does not move, and the answer names the item at fault.
9. **Given** a date that held typed totals and no entries, **When** a portion is logged to it, **Then** the typed totals become one quick-add entry first, as spec 014 already does.

---

### User Story 4 - Correct or remove a batch (Priority: P2, part 1)

The athlete cooked 6 portions, not 5; later a housemate ate one; at the end of the week they remove a batch they never cooked.

**Why this priority**: Real kitchens drift from the plan. Without correction the count is wrong within a week and the athlete stops trusting it.

**Independent Test**: Change a to-cook batch from 5 to 6 portions and see the shopping list follow; set a ready batch's portions left from 4 to 3; put a cooked batch back to to cook; remove a batch and see earlier days keep their entries; send a stale revision and see a conflict.

**Acceptance Scenarios**:

1. **Given** a batch to cook, **When** the athlete changes its portions with the current revision, **Then** the batch and the shopping list reflect the new number.
2. **Given** a ready or finished batch, **When** the athlete sets the portions left to a whole number from zero to its portions, **Then** the count is stored and the batch's state follows it (zero is finished, more is ready).
3. **Given** a cooked batch, **When** the athlete puts it back to to cook, **Then** it has no cooked date, every portion counts again toward the shopping list, and no logged day changes.
4. **Given** a batch in any state, **When** the athlete removes it, **Then** it no longer appears anywhere in the prep list and every entry it logged stays on its day.
5. **Given** a stale revision, **When** a change or removal arrives, **Then** it is rejected with the documented revision conflict and the stored batch is returned.

---

### User Story 5 - Prep the same again (Priority: P3, part 1)

Next Saturday the athlete reads the prep list and sees last week's two finished batches, each with the meal it came from and its portions, and adds both again.

**Why this priority**: Most athletes who prep repeat a few batches. The service only has to keep enough for the app to offer it; adding is User Story 1.

**Independent Test**: Finish a batch, read the prep list, and see it among the recently finished with its portions and the saved meal it came from; delete that saved meal and see the finished batch still listed without a meal to add from.

**Acceptance Scenarios**:

1. **Given** finished batches, **When** the prep list is read, **Then** the 10 most recently finished are returned, newest first, each with its name, portions, when it finished, and the saved meal it came from when that meal still exists.
2. **Given** the saved meal was deleted, **When** the list is read, **Then** the finished batch is still returned and names no meal.

---

### User Story 6 - Ask for a prep that fits what I need (Priority: P1, part 3)

The athlete's daily target is 2,700 kcal with 153 g protein. They ask for 5 days of lunches and dinners, prefer chicken and rice, and exclude dairy. The service answers with a draft: two meals with foods and amounts for one portion, 5 portions of each, what a day of the two gives beside the target, the shopping list, and two sentences on why. Nothing is stored.

**Why this priority**: This is the part that makes the app worth opening instead of a chat assistant: it proposes what to cook, sized to the athlete's own target, with numbers that are checked.

**Independent Test**: With a daily target that has calories and protein, ask for 5 days of two headings, and receive a draft whose every food is a catalog food, whose every value equals that food's facts times its serving and amount, whose meals each land near their share of the target, and whose shopping list equals the sum of the meals' foods times 5; read the prep list and saved meals and see nothing new.

**Acceptance Scenarios**:

1. **Given** a daily target with calories and protein, **When** the athlete asks for 1 to 7 days of one to four headings, **Then** a draft is returned with one meal per heading, each with a name, its heading, foods the athlete can log (food, serving, amount for one portion), what one portion gives, and as many portions as days asked for.
2. **Given** a draft, **Then** it also carries what a day of its meals gives beside the daily target, the shopping list for all of it, one or two plain sentences on why it looks this way, and which generator wrote it.
3. **Given** preferred foods and exclusions, **When** a draft is built, **Then** no food carries an excluded tag and preferred foods are used where they suit the meal.
4. **Given** any draft the service returns, **Then** each meal's calories and protein are within one tenth of that heading's share of the target, and every number in the draft is the service's own sum from food facts.
5. **Given** the athlete asks again with the same answers, **When** a second draft is built, **Then** it differs from the first where the allowed foods permit, and says so when they do not.
6. **Given** no daily target, or a target without calories, **When** a draft is asked for, **Then** it is refused with a stable answer naming what is missing, and nothing else changes.
7. **Given** asking for a draft, **Then** nothing about the athlete is stored: no meal, batch, entry, or target changes.

---

### User Story 7 - Use the draft (Priority: P1, part 3)

The athlete swaps broccoli for green beans in the dinner, changes lunch from 5 portions to 4, and accepts. Two saved meals and two batches to cook now exist, and the prep list's shopping list holds their foods.

**Why this priority**: A draft that cannot become the prep list in one step sends the athlete back to building every meal by hand.

**Independent Test**: Accept a draft of two meals after changing one amount and one portion count, and see two new saved meals with the changed amount, two to-cook batches with the changed count, and the shopping list for both; repeat the same request and see nothing added; accept a draft that would pass the saved meal limit and see nothing added.

**Acceptance Scenarios**:

1. **Given** a draft as the athlete left it, **When** they accept it, **Then** each meal is stored as a saved meal of theirs and a batch of it is added, to cook, with the portions and note it had, all in one step or not at all.
2. **Given** a meal name the athlete already uses, **When** the draft is accepted, **Then** the new meal gets a name they do not use and the answer says which.
3. **Given** the accepted meals and batches, **Then** each is validated like a saved meal and a batch made by hand, and from then on behaves exactly as one.
4. **Given** accepting would pass the saved meal limit or the open batch limit, **When** the request arrives, **Then** it is rejected with the stable limit error and nothing is added.
5. **Given** a retry with the same operation identity, **When** it arrives, **Then** the original answer is returned and nothing is added twice.

---

### User Story 8 - Ask in my own words (Priority: P1, part 3)

The athlete adds "no fish, nothing that takes more than 30 minutes" and receives a draft with more varied meals and a short note on how to cook each.

**Why this priority**: Variety, a request in words, and cooking steps are what a chat assistant gives and rules cannot. The owner chose Claude as the draft writer so the app is on par (Q4).

**Independent Test**: Ask with a short request and receive a Claude-written draft that honours it, carries a cooking note per meal, and still passes every check of User Story 6; turn the provider off and receive the engine's draft, which says the request was not used.

**Acceptance Scenarios**:

1. **Given** the service says it takes a request in words, **When** the athlete sends one of up to 200 characters, **Then** the draft reflects it and each meal may carry a short note on how to cook it.
2. **Given** a model-written draft, **Then** every food in it is one the service resolved to its catalog and every value is the service's, and a meal the service cannot resolve or bring near its share of the target is not returned.
3. **Given** the provider fails, times out, or is not configured, **When** a draft is asked for, **Then** the service's own engine writes the draft without the request in words and the answer says the request was not used.
4. **Given** the athlete has asked for more Claude-written drafts in a day than the documented limit, **When** they ask again, **Then** the engine writes the draft and the answer says when Claude-written drafts are available again.
5. **Given** any request to a provider, **Then** it carries only the target, the days and headings, the food choices, and the request in words.

### Edge Cases

- An item that names a private food the athlete archived after the batch was added still logs from that batch, as it does from a saved meal that holds it.
- A saved meal whose food cannot be shown right now (spec 028's unavailable item) can still be added as a batch; the batch is returned with that item marked unavailable and without a portion's totals, and a log of it names the item at fault.
- A food's serving is re-weighed after the batch was added: the batch follows spec 028's rule, matching the serving by label and using the food's current weight, so what the list shows is what a log stores.
- Two devices log the last portion at the same moment: both sets of entries are stored and the count ends at zero, never below.
- Deleting the entries a portion logged does not put the portion back; the athlete, or the app's undo, sets the number left.
- A log to a future date is rejected, following spec 012's date rules.
- Portions outside 1 to 30, a fraction, or a portions-left value above the batch's portions is rejected with a field-level validation error.
- A change that names a field the batch's state does not allow (portions on a cooked batch, portions left on a batch to cook) is rejected with a field-level validation error.
- Adding a batch from an unknown saved meal, or another athlete's, gets the shared not-found answer.
- A request in words is text from the athlete: it is length-limited, never logged, never stored, and can change only the draft it was sent with.
- A draft asked for with exclusions that leave no food for a heading is returned without that heading and says so, or refused when no heading can be filled.
- A target whose prepped share cannot be reached from the allowed foods within the tolerance: the draft is not returned and the answer says the foods allowed cannot reach the target.
- A draft is not stored, so accepting carries the draft's content; content that does not validate (an unknown food, an amount out of range) is rejected naming the meal and item, and nothing is added.
- An app built before this feature never calls these routes; entries a portion logged look like any other food entry to it, and saved meals behave exactly as before.
- Deleting the account removes the athlete's batches. Shared catalog foods stay.
- The account data export (spec 025) includes the athlete's batches. Drafts are not stored and are not exported.

## Non-Goals *(mandatory)*

- No batch, meal, or shopping list added by the service on its own: a draft is made only when the athlete asks, and saved only when they accept.
- No meals on days: a batch has no date to be eaten on, nothing is logged ahead of time, and the future-date rule of spec 012 is unchanged.
- No reminders, schedules, streaks, scores, or "use by" dates. The service stores when a batch was cooked as a plain fact and says nothing about how long food keeps.
- No second way to work out what the athlete needs, and no change to any target. Needs are the daily target the athlete saved.
- No values beyond calories, protein, carbohydrate, and fat (Q5).
- No chat, no follow-up questions from the service, and no stored drafts or draft history.
- No cooked weights, yields, or photos. Every portion of a batch is the same.
- No part portions or several portions in one log request; the entries are ordinary and can be changed afterwards.
- No pantry or stock of what the athlete already has, and no stored record of what was bought.
- No retailers, prices, carts, store availability, or handoff to a shopping service.
- No link from a food entry back to the batch that logged it.
- No change to saved meals, food entries, day totals, headings, targets, the calculator's numbers, Health import, search, barcode lookup, or recents.

## Requirements *(mandatory)*

### Functional Requirements

Part 1, the prep list:

- **FR-001**: The service MUST let an athlete add a batch from one of their own saved meals with a whole number of portions from 1 to 30. The batch MUST copy the meal's name, heading, and ordered items (food, serving, amount) at that moment and start as to cook.
- **FR-002**: An athlete MUST NOT hold more than 20 batches that are not finished; one more MUST return a stable, documented limit error.
- **FR-003**: The service MUST return the athlete's prep list in one read: batches to cook and ready batches (oldest first within each), the 10 most recently finished batches (newest first), and the shopping list. Every list MUST be empty, never absent, when it has nothing.
- **FR-004**: Each batch returned MUST carry its name, heading, state, portions, portions left, when it was cooked and finished (when it was), its note when it has one, its revision, its items with the current energy and macros of one portion, each item's amount for the whole batch, and the saved meal it came from when that meal still exists.
- **FR-005**: The service MUST NOT store energy or macro values on a batch. Values MUST be computed from the foods' current facts with spec 028's rules, including the unavailable-item rule and the serving-by-label rule.
- **FR-006**: The shopping list MUST hold one line per food across the batches to cook, with the food and the total weight needed, and the number of servings when every item of that food uses the same serving. Batches that are ready, finished, or removed MUST NOT count.
- **FR-007**: The service MUST let the athlete mark a batch cooked, which makes every portion left, and put a cooked batch back to to cook.
- **FR-008**: The service MUST log one portion of a batch to a date in one request, creating one food entry per item with spec 014's entry rules (facts taken at logging time, snapshot stored on the entry), in item order, under the heading named in the request, or else the batch's heading, or else none.
- **FR-009**: Logging a portion MUST be atomic: the entries, the day's totals, and the batch's count change in one transaction, or nothing changes and the error identifies the item at fault.
- **FR-010**: Logging a portion MUST take one off the portions left and never go below zero; it MUST NOT be refused because of the count or because the batch is still to cook, and a batch still to cook MUST be marked cooked by it.
- **FR-011**: The day's totals MUST equal the sum of the day's entries after a portion is logged, and typed totals on that date MUST first be converted as spec 014 requires.
- **FR-012**: The service MUST let the athlete change a to-cook batch's portions, set a cooked batch's portions left to any whole number from zero to its portions, change or clear a batch's note, and remove a batch, all under the batch's revision; a stale request MUST be rejected with the documented revision conflict and the stored batch.
- **FR-013**: A batch's state MUST follow its data: not cooked is to cook; cooked with portions left is ready; cooked with none left is finished.
- **FR-014**: Adding, changing, removing, logging, and accepting a draft MUST follow the documented idempotency rules; a verbatim retry MUST replay the original answer and MUST NOT move a count or add anything again.
- **FR-015**: Entries a portion logged MUST be indistinguishable from other food entries, and changing, finishing, or removing a batch MUST NOT change any entry already logged.
- **FR-016**: Changing or deleting a saved meal MUST NOT change a batch already added. An archived private food MUST still log from a batch that holds it.
- **FR-017**: Every batch MUST be scoped to the authenticated athlete with the shared not-found behaviour for unknown and foreign batches and meals, and account deletion MUST remove them.
- **FR-018**: The account data export MUST include the athlete's batches.

Part 3, the draft:

- **FR-021**: The service MUST build a prep draft when the athlete asks, from their current daily target, 1 to 7 days, one to four of the four headings, and optional preferred foods and exclusions as spec 032 defines them. Asking MUST store nothing about the athlete.
- **FR-022**: A draft MUST carry, for each heading it fills, one meal (a name, the heading, 1 to 20 items each a catalog food with a serving and an amount for one portion, what one portion gives, an optional note of at most 600 characters) and its portions; and for the whole draft what a day of its meals gives beside the daily target, the shopping list by FR-006's rule, a short reason, and which generator wrote it.
- **FR-023**: Each heading's share of the day MUST be the share spec 032's meal template gives that meal. Every meal in a returned draft MUST have calories and protein within one tenth of its share of the target.
- **FR-024**: Every food in a draft MUST be a food the athlete can log, and every value in a draft MUST be computed by the service from that food's facts with spec 014's entry rule. No value written by a model may be returned.
- **FR-025**: The service's own engine MUST be able to answer every well-formed request whose allowed foods can reach the target, with no provider configured, and MUST say so in a stable answer when they cannot.
- **FR-026**: The service MUST refuse a draft for an athlete with no daily target, or one without calories, with a stable answer naming what is missing.
- **FR-027**: The service MUST tell the app, in one read, whether drafts are offered and whether a request in words is taken, so the app shows only what will work.
- **FR-028** (amended 2026-12-31, see "Amendment A1"): Claude MUST be the writer of a draft wherever the provider is turned on by name (`PREP_DRAFT_PROVIDER=claude`) and has a key; a key alone MUST NOT turn it on. The service MUST take one optional request in words of at most 200 characters, MUST send the provider only the target, days, headings, food choices, and that request, MUST limit how many Claude-written drafts an athlete may ask for in a day, and MUST have its own engine write the draft when the provider is not configured, fails, is too slow, or the limit is reached, saying in the answer that the request in words was not used and, for the limit, when Claude-written drafts are available again. A request in words MUST NOT be stored or logged.
- **FR-029**: The service MUST accept a draft in one request that carries the draft's meals as the athlete left them: each MUST be validated like a saved meal (spec 028) and a batch (FR-001), stored as a saved meal and a batch to cook, with a name the athlete does not already use, in one transaction or not at all. Limits of spec 028 and FR-002 apply to the whole request.

All parts:

- **FR-019**: The change MUST be additive: no existing request, response, or error changes, and an app without meal prep keeps working. Part 2 MUST need no change to this service.
- **FR-020**: The public contract for every behaviour above MUST be documented in `docs/CONTRACTS.md` in the same change as the implementation.

### Key Entities *(include if feature involves data)*

- **Prep batch**: a number of portions of one meal that the athlete will cook or has cooked. Owned by one athlete. Name and heading copied from the meal, portions, portions left, when it was cooked, when it finished, an optional short note, revision, and the saved meal it came from while that exists.
- **Prep batch item**: one food in a batch, copied from the meal. Position, food reference (catalog or the athlete's own), serving (label and grams), amount for one portion.
- **Shopping line**: not stored. One food across the batches to cook with the total needed.
- **Prep draft**: not stored. Meals with portions, a day of them beside the target, the shopping list, a reason, and the generator that wrote it.
- **Daily target** and **calculated plan** (specs 012 and 032): read, never changed.
- **Saved meal** (spec 028), **food entry** (spec 014), **nutrition day** (spec 012): unchanged in shape. Accepting a draft creates saved meals; logging a portion creates one entry per item.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A portion of up to 20 foods is logged with a single request from the app, and the athlete sees the day and the count updated in under one second on a normal connection.
- **SC-002**: In 100% of automated scenarios, a day's totals equal the sum of its entries after a portion is logged, including two devices logging at once.
- **SC-003**: In 100% of automated scenarios, a failed or repeated portion log leaves the day with either all of the portion's entries once or none of them, and the count moved once or not at all.
- **SC-004**: In 100% of automated scenarios, the portions left never fall below zero or rise above the batch's portions.
- **SC-005**: In 100% of automated scenarios, each shopping line equals the sum over to-cook batches of weight times amount times portions for that food.
- **SC-006**: In 100% of automated scenarios, changing or deleting a saved meal, or changing or removing a batch, leaves every previously logged day unchanged.
- **SC-007**: No athlete can read, change, log, or infer another athlete's batches, saved meals, or private foods, in automated ownership tests.
- **SC-008**: An app built before this feature passes its existing nutrition, food logging, saved meal, and calculator scenarios against the new service without change.
- **SC-009**: Across a matrix of targets (every goal, small and large bodies), day counts, heading choices, and exclusions, 100% of drafts the service returns have every meal within one tenth of its share for calories and protein, and every value reproducible from the food facts.
- **SC-010**: The service's own engine answers a draft request in under two seconds; a model-written draft answers, or falls back, within 30 seconds.
- **SC-011**: In automated tests of the provider boundary, no request to a provider contains identity, body numbers, history, or logged food, and no model-supplied number appears in any draft.
- **SC-012**: From asking to an accepted prep list (two meals, five days) takes one draft request and one accept request.

## Wording for `docs/PRODUCT.md`, once approved

Section "Nutrition", replacing the parts of "Not a diet product" that say no meal plans, no recipes, and no grocery lists, and extending the calculator's "when the athlete asks":

> **Prep is the athlete's own list.** An athlete may keep a list of meals to cook in batches, each a number of portions, see what to buy for them, and log a portion when they eat one. GymPulse puts no meal on a day, logs nothing ahead of time, and sends no reminders. It says how many portions are left and nothing about how long food keeps. The shopping list is a sum of the athlete's own foods: no shops, prices, or carts.
>
> **A prep can be proposed, never imposed.** When the athlete asks, GymPulse may propose a prep sized to the daily target they saved, from foods they eat. It is a draft: the athlete changes it, accepts it, or leaves. Every food is a real food with its source and every number is added up by GymPulse, whatever wrote the draft. What the athlete needs is still the target they chose.

## Rollout

1. Part 1 of this API change ships and deploys first. It is additive (the next minor contract version after 1.30.0), so older apps are unaffected. The app's part 1 follows and hides meal prep when the server does not offer it.
2. Part 2 is app only and can ship with or after the app's part 1.
3. Part 3 is built engine first (it is also the checker and the fallback), then the Claude-written draft behind the same request, and ships with both. The provider key is configuration: without it the engine answers and nothing is "disabled". The app shows the draft entry only when the service says drafts are offered.
4. No backfill: no existing data changes, and nobody has batches until they add one.

## Assumptions

- Specs 014, 028, and 032 are deployed wherever this ships; their food, entry, day-total, saved meal, heading, target, template, idempotency, and revision rules are reused as they stand.
- Logging a portion writes the day's totals once for the whole portion, not once per item.
- Every portion of a batch is an equal share: the athlete divides what they cooked into the number of portions they said.
- The migration takes the next free number at implementation time (064 or later; 063 is the newest as of 2026-12-29).
- 20 open batches and 30 portions are generous for one athlete's kitchen and keep the read and the shopping list bounded (at most 400 items before foods are merged).
- The calculator's food list (18 USDA foods, spec 032) is what the service's own engine builds from; widening that list is plan-stage work and decides how plain the engine's drafts are.
- The Claude-written draft reuses the provider boundary, configuration, and daily limit pattern of program generation (spec 015) rather than adding a second one. Unlike program generation, where the engine is the default writer (spec 016), here Claude is the intended writer and the engine is the fallback, by the owner's answer to Q4. Amendment A1 ships the engine first and makes Claude a setting to turn on.
- The app's privacy text names the AI provider for program generation today; whether it must also name meal prep drafts is checked at the plan stage.
- One tenth is a starting tolerance for a draft meal against its share, not science; it is changed only here and in the engine.

## Amendment A1: ship with the engine first (2026-12-31)

The owner decided to ship meal prep before the first live check of the Claude writer (T041), and
to add Claude later. So that a deploy cannot start sending requests to a provider that has never
been checked live, Claude is now a setting to turn on, not a default:

- `PREP_DRAFT_PROVIDER` defaults to `engine`. `claude` turns the Claude writer on and needs
  `ANTHROPIC_API_KEY`. A key alone turns nothing on, because the same key may be set for program
  generation.
- Nothing else changes: the contract, the checks on a Claude draft, the daily limit, the
  fallbacks, and what a client is told (`drafts.request` is `false` while the engine writes).
- Turning Claude on later needs no client release. Before it is turned on: T041 (a live check,
  with the owner's agreement on spend), 30-day data retention on the provider account for the
  default model, and a line on the privacy page naming the provider.

