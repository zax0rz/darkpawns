---
title: "Watch a game with Observer"
description: "Watch an authorized character in Dark Pawns Observer, rewind a fight, switch between party members and find a bookmarked command after you close the game."
type: guide
audience: players
verified: v0.1.0
---

Did Wren flee at 5 [HP](/docs/reference/glossary/), or did the game do it for her? Use the sample fight to find out, then watch a live game with the same controls. Observer can watch and rewind play. It can't send commands.

## Before you start

- Open the Dark Pawns Observer desktop review build. The sample works offline.
- For a live game, get the game's web address and a separate observer token from the server operator. Keep your character password to yourself.
- For an offline copy, ask for history and export access before the game.

## Read a fight

1. Choose **Watch a sample**.

   Wren has 5 of 21 HP at event 16. Her **Wimpy** setting is 5. Automatic flight checks for HP *below* that setting.

   ![Wren has 5 of 21 HP. Select Rook or Hester on the same timeline to see that character's view.](/media/docs/observer-reading.png)

2. Press Right once.

   At event 17 the game receives `flee` from the client. The record doesn't say who pressed a key or whether a script sent it.

3. Press Right again.

   The game runs the command at event 18. The escape message comes later, at event 20.

4. Choose **Rook** or **Hester** on the timeline.

   The clock stays put. Each party member sees a different transcript.

5. Choose **Wren** to return to her view.

A program that plays often sends `look`, `exits`, `inventory` and `score` before each choice. **Fold checks** shows such a round as one line. Combat lines stay visible. Turn it off to see every event. In a live game, choose **Playback** first.

## Find the command again

1. Press Ctrl+F. On a Mac, use Command in place of Ctrl.
2. Type `flee` in **Search Wren**.
3. Choose **command** under **Event category**.

   ![Find shows Wren's two command events for flee. Event 18 marks execution. Event 17 marks input.](/media/docs/observer-find.png)

4. Select event 17.

   **Clear** removes the filters and keeps your place.

5. Press Ctrl+B.
6. Enter a **Private note**.
7. Choose **Bookmark**.

   The sample and its bookmarks are gone once you close Observer. Bookmarks on runs you keep stay with them.

## Watch live

1. Choose **Connect to a game**.
2. Enter the game's HTTPS address without a path under **Server address**.

   The address for a game on another computer looks like `https://game.example.org`. Only a game running on this computer can use a loopback address like `http://127.0.0.1:4350`.
3. Choose **Check compatibility**.

   Look for **Observer v1** and the server build.

4. Paste the **Observer token**.
5. Check the two choices below the token. Both start ticked.

   **Stay signed in on this computer** puts the token in your system keyring, and Observer connects by itself next time. **Keep runs on this computer** saves every session you have permission to copy, including available history. Clear it for temporary viewing.

6. Choose **Connect**.
7. Select a character under **Playing**.

   Observer opens the first one to start playing by itself.
8. Press Space to pause your view.

   The game continues. Use Left and Right to step by event, Shift+Left and Shift+Right for commands, or Alt+Left and Alt+Right for rounds. **Character** shows the last known sheet at that point.

9. Choose **Follow live** to catch up.

## Return to a recording

1. Select a run under **Past runs**, or choose **All runs** to see every recording.
2. To search inside them, choose **All runs** and then **Find in recordings** or press Ctrl+Shift+F.
3. Enter a phrase from the fight.
4. Select a result to open that event.
5. To return to your notes, press Ctrl+B.

   Under **Bookmarks**, select the event you saved. **Latest** goes to the end of a recording.

## Keep or remove a copy

1. Open **Settings** to check **Days to keep**.

   The default is 30 days without new events. The limit covers favorites and notes. **Apply and prune** deletes older recordings immediately. Observer checks again on startup.

2. To remove a recording of a session the game still lists, choose **Sign out** in **Settings** first.
3. Under **All runs**, choose the trash button beside the run.
4. Choose **Delete run** only if you want to remove that recording and its notes.

   To remove a remembered token as well, use **Settings → Saved servers → Forget**.

## Did it work?

In Wren's sample, event 17 comes before the escape. After you reopen Observer, a bookmark on a run you kept takes you back to the same event.

## If it didn't work

- **Nobody yet**. Ask the operator to check which characters you can watch before the player enters or reconnects.
- **No runs yet**. Check whether **Keep runs on this computer** was ticked and you had both history and export access. Signing out clears temporary play.
- **Interrupted**. Check the game address and connection. If a grant expired, ask for a new token. See [Observer can't connect](/docs/host/observer-troubleshooting/).

## Related

- [Enable Observer on a server](/docs/host/observer/)
- [Observer events and replay](/docs/reference/observer/)
- [Connect a client to play](/docs/play/connect-client/)
