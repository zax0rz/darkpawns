# Native Dark Pawns broadcast walkthrough

Use a test character and quiet rooms. Assume anyone with viewer access can
see the stream. Room descriptions, visible occupants and items can identify
people and places. Use only consenting participants and harmless test text.
Leave clips off. Keep any separate client broadcaster stopped throughout.

1. Install the matching Dark Pawns Mudlet package (1.6.0 for this candidate).
   Reconnect with GMCP enabled. Check that the sidebar still updates.
2. Type `dp live Native test`. Read the local preview. A preview alone must
   never start pairing. Type `dp live confirm` once. Approve only at the
   expected hub (https://mudcast.org for production). Keep codes private.
   Wait for LIVE and record the effective delay. If unavailable, stop here.
3. Open the supplied viewer link in a separate browser window. Type `look`
   in a quiet room and note the time. The new room view should arrive only
   after the displayed delay (30 seconds minimum on the default server).
   Check a fresh viewer too. If output appears early, use `dp panic`.
4. Have a consenting second character send a tell with a harmless unique
   phrase. Reply with a different phrase, then move to a second quiet room.
   After that room arrives, neither phrase should appear. Check that another player’s speech and
   your private channels stay out. Without a second character, mark this
   test pending.
5. Type `dp mask`, wait for acknowledgement, move and type `look`. After
   the delay, check both viewers for absence of the new room description
   and map. Earlier published text may remain. Type `dp unmask`, wait for
   acknowledgement, then `look` and verify normal delayed delivery.
6. Move to a distinct test room and immediately type `dp panic`. Wait for
   confirmation and check blackout. Return to the previous room while
   blacked out. Wait past the delay and join again in a fresh viewer.
   The purged room must never appear. Type `dp unmask`, wait for confirmation
   and type `look`. Only the safe room should resume after the delay.
7. Type `dp stop`. Confirm the broadcast ends, the sidebar still works and
   a reconnect does not restart the broadcast. Record times and pass/fail
   for each step without copying private game text or pairing information.


## Gameplay acceptance run

Use a disposable character, leave clips off and read `dp share` before
confirming. In a safe test area, say a harmless marker, use a built-in
social, check equipment and look at a standard score. Verify the private
balance and clan fields stay out. Fight a weak NPC in the Recruitment
Center. Have a second person watch without seeing the game window.
Can they tell who fought, which attacks landed, who won and what XP
was awarded? Record missing events and ordering errors. Check a late
viewer as well. Compare the rhythm with the archived `amber121200` and
`ericsolo` logs without copying real conversations into test fixtures.

Stop, set `dp share say off`, pair again and repeat the speech marker.
Check that the marker stays out even after a later visible event arrives.
Repeat with the admin setting off and the player's setting on. Try a save
during pairing and during play. Both must be refused. Recheck after a
restart on a disposable instance to verify settings persist.
