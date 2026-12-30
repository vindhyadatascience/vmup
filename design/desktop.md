# The design of the desktop app

This is the design that `cmd/vmup-app` implements, with Wails FluidUI. The code is the reference for exact values: tokens are in `theme.go`,
shared components in `ui.go`. Change this page and the code together.

Contents: [principles](#principles) · [structure](#structure) · [layout](#layout) ·
[tokens](#tokens) · [components](#components) · [states](#states) ·
[screens](#screens) · [keyboard](#keyboard) · [toolkit notes](#toolkit-notes) ·
[not done yet](#not-done-yet) · [round log](#round-log)

![A running VM](screens/light-1040x700/vm-overview.png)

## Principles

1. **The machine is the place.** People come to use a VM. Its tunnels, terminals, files
   and history are on its own page, not in app-wide sections.
2. **One primary action per view**, filled with the primary colour: Start on a stopped
   VM, Open all or Browse in the tunnels of a running one, New disk… on the disks page.
   Everything else is outlined or plain text. Stop is never primary.
3. **The terminal gets the room.** It has no frame, no card and no second title bar. It
   has its own tab, and in a large window the empty part of the overview too.
4. **Say it in words.** Status is a shape, a colour and a word. Raw values such as
   `TERMINATED` are not shown.
5. **What costs money or loses something asks first**; everything else just happens.
   Destroying a VM needs its name typed.
6. **Long work never blocks.** It is reported where it was started, in the sidebar and
   in Activity, and can be left alone.

## Structure

```
Sidebar                       Page
├ (window buttons) Search ⌘K  ├ Machine
├ Machines  refresh + ⋯       │  ├ Overview   tunnels, signing in, disks, machine;
│  ├ Running · n              │  │            large: a terminal or recent activity below
│  ├ Status unknown · n       │  ├ Files      upload, download, recent copies
│  └ Not running · n          │  ├ Activity   this VM's operations and their logs
├ This computer   terminals   │  └ terminals  one tab each, or side by side
├ Data disks      count       ├ This computer: terminals only
├ Activity        running     ├ Data disks
└ Settings                    ├ Activity (all)
                              ├ Settings
                              └ New VM / Edit VM, Setup, Create your first VM
```

The VMs that cost money are on top. One that is starting or stopping is under Running,
because it is paid for too. Inside a group the order is by name. The titles of the groups
are left out when all VMs are in the same one. ⌘1 to ⌘9 and the palette count in this order.

Alternatives that were rejected:

| Alternative | Why not |
| --- | --- |
| Sections first (VMs, Tunnels, Transfers, Terminals) | Each task on one VM crosses three sections, and each section asks "which VM?" again. |
| A page with a list of VMs, then a detail page | The sidebar already is that list, always in sight. It would be an extra click each time. |
| Terminals docked under the details at every size | Both get half the height; at 560 px a terminal has 12 lines. A tab gives it everything. Only where the overview leaves at least 300 px empty, in windows from 1360 wide, is the terminal also below it. |
| Terminals in one app-wide area | With several VMs it is unclear which one a shell belongs to. The sidebar counts each VM's terminals instead. |
| Transfer as a section | A copy always has a VM at one end. Files is a tab of it, and running copies are in Activity too. |

"This computer" has a page like a VM's, with terminals and no other tabs. It is with the
places at the bottom and not in the list of machines: it is never started, stopped or paid
for, and there it stays in sight however many VMs there are.

## Layout

| Part | Size |
| --- | --- |
| Sidebar | 236 wide; 208 when the window is under 900 |
| Header (name, status, actions) | 52 high |
| Strip of tabs | 36 high |
| Content of a page | padding 24, at most 920 wide; 1320 with three columns |
| Forms, settings and Files | a column of at most 640; two columns from 1360 |
| Terminal below the overview | the rest of the window, if that is at least 300 high |
| Rows of the sidebar | 44 high for machines, 2 apart; 24 for a group's title; 30 for places |

The smallest supported size is 800x560. What changes with the size:

| | under 900 | 900 to 1359 | from 1360 |
| --- | --- | --- | --- |
| Overview | 1 column | 2 columns (1 below about 980) | 3 columns, and below them the terminal last used or, with none open, recent activity |
| Forms, settings, Files | 1 column | 1 column | 2 columns |
| Pairs of fields in a form | stacked | side by side | side by side |
| Activity | list above the log | list beside the log | list beside the log |
| Split terminals | the active one only | side by side | side by side |

- The header, the strip and banners stay; only the page under them scrolls. In the
  sidebar only the machines scroll, and the selected one is scrolled into sight.
- Long names end in "…" in the sidebar and in the header. The status and the buttons
  beside them are never pushed out. The image shows the longest name in a small window:

![Many VMs, small window](screens/light-800x560/many-vms.png)

- On macOS the title bar is hidden and the window's three buttons are in the top row of the
  sidebar, with Search beside them. That is why the row exists: the buttons end 79 from the
  left and Search starts at 88. Elsewhere Search has the row to itself. When only the
  terminal is shown its tabs start right of the buttons.
- Forms start at the left edge that the header and all other pages have, and are not
  centred: a centred column would jump sideways from page to page and stand apart from its
  title. In a wide window a second column takes the room instead. No field gets wider than
  in the 640 column by more than a few pixels, so help is still read next to its field.

## Tokens

**Spacing** is 4, 8, 12, 16, 20, 24, 32. Inside a row 8 or 12, between cards 24,
padding of a page 24.

**Type** is the toolkit's sans; the terminal's monospace is for what people copy or type
(user names, commands, logs).

| Token | Size | For |
| --- | --- | --- |
| `textSmall` | 12 | second lines, help under fields, facts' names |
| `textBody` | 13 | everything else; weight 500 on controls, 600 on names and section titles |
| `textTitle` | 15, 600 | the title of a page |
| `textLarge` | 20, 600 | the title of setup |

**Radii**: 10 for cards, 6 for rows and controls.

**Colours** (light / dark):

| Token | Light | Dark | For |
| --- | --- | --- | --- |
| Background | `#f8f7f4` | `#26262e` | page |
| Sidebar | `#efede6` | `#1f1f26` | sidebar |
| Card | `#ffffff` | `#2f2f38` | cards, inputs |
| Foreground | `#2b2b3a` | `#ececf2` | text |
| Muted text | `#62626f` | `#a9a9ba` | second lines |
| Primary | `#542f83` | `#6464cf` | the primary action |
| Accent, its text | `#e6def0`, `#42246a` | `#3a385e`, `#e2e2ff` | the selected row |
| Border | `#dedbd0` | `#454552` | cards, rules |
| Input edge | `#89857a` | `#80809a` | inputs and outline buttons |
| Focus ring | `#7d55b3` | `#a3a3f5` | keyboard focus |
| ok, wash | `#1f7a4a`, `#e6f2ea` | `#63c995`, `#26392f` | running, open, done |
| warn, wash | `#8a5600`, `#f9efdc` | `#e8b45a`, `#40372a` | changing, attention |
| bad, wash | `#b3261e`, `#fbe9e7` | `#f28b82`, `#452d30` | failed, destructive |
| info wash | `#eee8f5` | `#33334d` | banner of something running |
| Disabled fill, text | `#eceae3`, `#9b9a9f` | `#2c2c35`, `#71717f` | what cannot be used |
| Terminal | `#ffffff` | `#1a1a20` | its background; 16 ANSI colours are in `theme.go` |

`TestTextIsLegible` holds text and status colours to a contrast of 4.5 on every surface
they are used on, including the selected row. Disabled text is exempt on purpose.
`TestEdgesAreVisible` holds the edges of inputs and outline buttons, and the focus ring, to 3.

## Components

| Component | Rules |
| --- | --- |
| Primary button | One per view; with several tunnels open, each has its Browse. An icon only if it says more than the word. |
| Outline button | Other actions in headers, rows and dialogs. Its edge is as strong as an input's. |
| Text button (`link`) | Actions beside a section's title or in a banner. Its text lines up with the card's edge. |
| Icon button | Only for refresh, add, more, copy, show, close, split and full height. Always has a tooltip and an accessible name. |
| "…" after a label | More is asked before anything happens. |
| Status glyph | Filled circle: running. Ring: stopped or suspended. Half circle: changing. Triangle: something else. Never alone: the word is next to it. A tunnel has a plug: joined when open, apart when closed. |
| Section | A 600 title, its actions at the right, then a card. |
| Card | Rows separated by rules, not cards in cards. |
| Fact | Name at the left in muted text, value, then copy or show. |
| Field | Label above, help below. What is wrong with it takes the place of the help, in `bad`, until its value changes. What is wrong with a form as a whole is above it, in a box with the `bad` wash. |
| Banner | Full width under the strip: glyph, what, detail, actions. One at a time. |
| Toast | Bottom right, only for the end of work the person is not looking at. It says what has happened, as "Started training", then "It took 2s." A failure ("Start training failed") has Show log and stays until it is dismissed, its log or VM is shown, or it is tried again. At most two failures at once, so that there is room for other toasts. Never together with a banner that says the same. |
| Question | Title is the question, text is what follows from it, the button is the verb ("Stop VM", not "OK"). |
| Menu | At most three groups; the destructive item is last, alone and in `bad`. |

## States

Every page has these, and the port must keep them:

| State | What is shown | Picture |
| --- | --- | --- |
| Loading | Placeholder rows in the sidebar and "Reading your VMs…"; This computer already works | [loading](screens/light-1040x700/loading.png) |
| Empty | What goes here and its primary button | [empty](screens/light-1040x700/empty.png) |
| Not set up | Three steps, the first open one has the button, and says it if its login failed | [setup](screens/light-1040x700/setup.png), [setup-failed](screens/light-1040x700/setup-failed.png) |
| Login ran out | Banner over the whole page with Log in; everything else stays usable. After the first of two logins it says so, "Logged in to Google Cloud.", and what the second is for | [login-notice](screens/light-1040x700/login-notice.png) |
| Login done | The banner goes away; only then a toast says it | [login-done](screens/light-1040x700/login-done.png) |
| Working | Half circle and "Starting…", banner with the last line of the log, Show log and Cancel; "1 running" at Activity | [vm-busy](screens/dark-1040x700/vm-busy.png) |
| Failed | "Start failed" in the sidebar, banner with the reason, Show log and Try again; "Failed" at Activity | [vm-failed](screens/dark-1040x700/vm-failed.png) |
| Disabled | Flat grey, no edge or shadow. An action that cannot work now stays in place, disabled, if its place teaches something, such as Start while starting; otherwise it is left out, such as Open terminal on a stopped VM | [vm-busy](screens/light-1040x700/vm-busy.png), [menu-stopped](screens/light-1040x700/menu-stopped.png) |
| Keyboard focus | A ring of 2 px in the ring colour. Not shown for the mouse | [keyboard-focus](screens/light-1040x700/keyboard-focus.png) |
| Terminal ended | Its text stays, with a banner and "Open it again" | [terminal-ended](screens/light-1040x700/terminal-ended.png) |

![A start that failed, dark](screens/dark-1040x700/vm-failed.png)

## Screens

All pictures are in [screens](screens/), in `<theme>-<width>x<height>`, for light and
dark at 800x560, 1040x700 and 1600x1000, with the same file names (`terminal-split` is
missing at 800x560, where there is no split, and `vm-overview-terminal` is only at
1600x1000). The three rings at the top left stand for macOS's window buttons, which a window
off the screen does not have.

### Machine: header and overview (vmup-3np.e3vm, tunnels vmup-3np.g5op)

`machine.go`, `sidebar.go`. [vm-overview](screens/light-1040x700/vm-overview.png),
[vm-stopped](screens/light-1040x700/vm-stopped.png), [menu](screens/light-1040x700/menu.png)

- Header: glyph, name, status word, then Start (primary) or Stop… (outline), then ⋯ with
  Edit…, Attach disk…, Open in another terminal, Open shell through a tunnel, Destroy….
- Tunnels come first because they are why most VMs run. There are two verbs, open and
  close, and Browse for what an open one is for. A closed row has Open; an open row has
  Browse (primary) and Close. The section's title has one switch for all: Open all until all
  are open, then Close all. It is primary while none is open, and absent with a single port.
- "Browse" is short enough to stand beside Close in a narrow column. Its icon, its tooltip
  ("Open localhost:8787 in the browser") and its accessible name say what it does, and the
  palette has the long form.
- While a tunnel is opened or closed its row says "Opening…" or "Closing…"
  ([tunnel-opening](screens/light-1040x700/tunnel-opening.png)).
- The second line says the state in words and guesses the program from the port: "Open ·
  usually RStudio". A stopped VM's tunnels are listed without buttons.
- Signing in: user name, password (hidden until asked) and the SSH command, each with copy.
- Closed tunnels, facts and disks are quiet; changing them is a text button.
- In a large window the last used terminal of a running VM is below the cards
  ([vm-overview-terminal](screens/light-1600x1000/vm-overview-terminal.png)). ⌘W closes it
  and ⇧⌘F gives it the window. With none open there are a row to open one and the last six
  operations of the VM, each with its log
  ([vm-overview](screens/light-1600x1000/vm-overview.png)). A VM that is not running has
  only the operations.

![The overview in a large window](screens/light-1600x1000/vm-overview-terminal.png)

### New and edit VM (vmup-3np.e3vm)

`form.go`, `ports.go`. [vm-new](screens/light-1040x700/vm-new.png),
[vm-new-ports](screens/light-1040x700/vm-new-ports.png),
[vm-review](screens/light-1040x700/vm-review.png),
[vm-edit](screens/light-1040x700/vm-edit.png),
[vm-edit-review](screens/light-1040x700/vm-edit-review.png)

- A page, not a dialog: it is long and people look things up while filling it in.
- Cancel and Review… are in the header, always in sight. Review shows what will be made
  and the price by the hour; only its button creates.
- When editing, what cannot change is a list of facts and not disabled fields.
- Wide: name, place and machine at the left, ports and access at the right; when editing,
  machine and ports at the left, access and the facts that cannot change at the right.
- Region, zone, image and type are chosen from what the project offers, and typed if that
  cannot be read. Only types that can run the image are listed, each with its size and price.
  Review… is disabled while something is being read, and the title says so.
- Ports are rows: local port, port on the VM (the same if left empty) and an optional label,
  which the overview shows in place of its guess. RStudio and Jupyter are offered until there
  is a row for them. A local port that another VM uses too is pointed out, not refused.
- Pressing Review… says at the fields what is missing or wrong, and puts the keyboard at the
  first. Core checks the rest, and `formProblems` maps its names to fields.
- A change that may replace the VM, such as another boot disk size, says so in a box with the
  `bad` wash, and its button is destructive.

### Data disks (vmup-3np.f4dk)

`disks.go`, `diskforms.go`. [disks](screens/light-1040x700/disks.png),
[disks-many](screens/light-1040x700/disks-many.png),
[disk-new](screens/light-1040x700/disk-new.png),
[disk-new-wrong](screens/light-1040x700/disk-new-wrong.png),
[disk-review](screens/light-1040x700/disk-review.png),
[disk-busy](screens/light-1040x700/disk-busy.png),
[disk-import](screens/light-1040x700/disk-import.png),
[disk-attach](screens/light-1040x700/disk-attach.png),
[disk-larger](screens/light-1040x700/disk-larger.png),
[disk-detach](screens/light-1040x700/disk-detach.png)

- One row per disk: name, size, type, zone and project, and where it is attached or what is
  wrong with it, such as "Not found in Google Cloud". The likely next
  step, Attach… or Detach…, is a button; Make larger…
  and Delete… are in ⋯. An attached disk cannot be deleted.
- While something is done to a disk its row says what, with the last line of the log, Show log
  and Cancel in place of the other buttons. One that is being created or imported has a row
  on top.
- From six disks on there is a filter, by words or by property (`zone:us-east1`, `vm:analysis`).
- Dialogs, since they are short. In a small window their fields scroll and the buttons stay.
  Creating and enlarging are reviewed with the price by the month; Back returns to the form
  as it was left. The review does not give its button the keyboard, so that Enter twice does
  not create a disk.
- `dialogForm` says what is wrong at the field, as in the VM form. While a dialog is checking,
  its buttons other than Cancel are disabled and a spinner is beside them.
- Region and zone are chosen from what the project offers; the zone is typed if that cannot
  be read.
- A disk that other VMs share can only be attached read only, so Access is fixed and says why.
  Attach… starts from the disk, or from a VM's page, ⋯ or the palette. Detach disk… in a VM's
  ⋯ takes one or all of its disks.

### Terminals and files (vmup-3np.h6tm)

`terminal.go`, `termglass.go`, `termfind.go`, `files.go`. [terminal](screens/light-1040x700/terminal.png),
[terminal-split](screens/light-1040x700/terminal-split.png),
[terminal-focus](screens/dark-1600x1000/terminal-focus.png),
[terminal-program](screens/dark-1040x700/terminal-program.png),
[terminal-find](screens/light-1040x700/terminal-find.png),
[terminal-ended](screens/light-1040x700/terminal-ended.png),
[vm-files](screens/light-1040x700/vm-files.png),
[vm-files-wrong](screens/light-1040x700/vm-files-wrong.png),
[vm-files-copying](screens/light-1040x700/vm-files-copying.png)

![Two terminals side by side, dark](screens/dark-1040x700/terminal-split.png)

- Terminals are tabs right of the pages, after a rule. + opens another. From two on they
  can be side by side; a 2 px line on top marks the one that has the keyboard.
- "Only the terminal" (⇧⌘F) hides the sidebar and the header. The tabs stay.
- A terminal takes the keyboard as soon as it is shown, and after split or full height.
- Closing one that is still connected asks. One that ended is closed at once. It says that
  the connection (or the shell) has ended, the exit code unless that is 0, and offers
  Reconnect and Close.
- The wheel scrolls back. In a program with the whole screen it sends arrow keys, so that
  less and vim scroll, or the wheel itself if the program asked for the mouse. A touchpad
  moves line by line with the finger. Typing scrolls to the end again.
- Two clicks select a word or path, three a line, and ⌘ click (Ctrl elsewhere) opens a web
  address. With Option (Shift elsewhere) text can be selected in a program that has the mouse.
- Find (⌘F) is a bar over the top right corner of the terminal. It starts at the newest
  output and goes up with Enter, down with Shift+Enter, says "3 of 12", and ignores case.
  Escape closes it and gives the keyboard back.
- Lines and blocks drawn with characters join without gaps, from row to row and beside each other.
- Another terminal of the computer is opened from ⋯ or the palette.
- Files: upload or download, a path at each end, drop anywhere on the page. A path that is
  missing or does not exist is said at its field, which gets the keyboard. One file or
  folder is copied at a time; of several dropped the first is taken, and the page says so. Running and
  recent copies are below, or at the right in a wide window, with their own progress, so
  there is no banner on this tab.

### Activity (vmup-3np.g5op)

`activity.go`, toasts in `screen.go`. [activity](screens/light-1040x700/activity.png),
[activity-running](screens/light-1040x700/activity-running.png),
[vm-activity](screens/light-1040x700/vm-activity.png),
[toast](screens/light-1040x700/toast.png)

- Newest first, with the time and how it ended. The log is monospaced and can be
  copied. Try again is next to a failure, and then the log of the new attempt is shown.
- What a tool such as Terraform said is indented and muted; warnings are in `warn` and begin
  with "Warning".
- The log stays at its end while it grows. Scrolling up stops that, and scrolling back to
  the end resumes it. The list and the log keep their place when something changes.
- The newest operation is shown until another is picked. The pick is forgotten on leaving.
- The VM's tab is the same component with only its operations.
- The words are the same everywhere: "Start training", "11:54 · done in 2s", "failed".
- A toast is left out where the page says it: in Activity, and on the VM's own page, which
  has the banner. A copy that worked is said by its row on Files, so elsewhere it gets one.

### Setup, login and settings (vmup-3np.i7st)

`settings.go`. [setup](screens/light-1040x700/setup.png),
[settings](screens/light-1040x700/settings.png),
[setup-install](screens/light-1040x700/setup-install.png),
[setup-waiting](screens/light-1040x700/setup-waiting.png),
[setup-failed](screens/light-1040x700/setup-failed.png),
[settings-wrong](screens/light-1040x700/settings-wrong.png),
[settings-folder](screens/light-1040x700/settings-folder.png)

- Setup takes the whole window until it is done, with a way past it: "Show my VMs anyway",
  or "Set up later" if there are none. ⌘, works there too, since the VMs may be in another
  data folder. Once all was set up, a login that runs out has only the banner, so that it
  does not cover the terminals.
- Check again says so if gcloud is still not there.
- While a login waits for the browser there are Cancel and Copy link, for a browser that
  did not open. A failed one says at its step what gcloud reported, with Show log, and has
  no toast.
- Wide: what is about the app at the left, what is about VMs and files at the right.
- Choices in Settings apply at once. Typed values have a Save button that is enabled only
  when there is something to save; Enter does the same. What is wrong is said at the field.
- The theme is kept in `settings.json`. `VMUP_THEME` goes before it, for pictures.
- Change… shows what is in the old and the new data folder, by name, and asks whether to
  move it along or leave it behind, and what that means. If a name is taken in the new
  folder, it says which, and only leaving is possible. The app does not ask again after
  that, unless what is there has changed since.

### Command palette (all)

`palette.go`. [palette](screens/light-1040x700/palette.png),
[palette-search](screens/light-1040x700/palette-search.png)

What can be done with the VM shown comes first, then places, then the rest. Each new
action of the app must be added to `actions`, which also gives it its shortcut's hint.
The title of a group is only there with its actions. The list shows 300 px and scrolls;
`paletteList` sets its height so that the edge cuts through an action, which shows that there
is more, and never comes right after a title.

### Tray and notifications (vmup-3np.j8tr)

`tray.go`, `notify.go`; what the menu says is in `internal/desktop/tray.go`.

![The menu of the tray icon](screens/tray.png)

- Closing the window hides it, with its terminals, and the icon brings it back. Quit is in the
  menu and in macOS's own, and asks if work or a terminal would end with it.
- On Linux without a D-Bus session bus there is no icon (`traybus_linux.go`): Wails 3.2.0
  panics when it sets one. Closing the window is then the same as Quit.
- The menu uses the words and order (Running, Status unknown, Not running) of this page, with
  the titles of the groups if there are two at least. A menu bar icon has one colour, so nothing
  depends on colour:

  | Status | Shape | Words in the menu |
  | --- | --- | --- |
  | Running | filled circle | "analysis: running, 1 tunnel" |
  | Starting, stopping | half circle | "training: starting…" |
  | Stopped, suspended | ring | "training: stopped" |
  | Anything else | triangle | "training: status unknown" |
  | Login needed | triangle | "Log in to Google Cloud…" as the first item |

- Each VM has a submenu: Browse for each open tunnel, all tunnels, Stop VM… or Start VM, and
  Show in vmup. Stop asks in the window, which comes to the front for it. Until it is answered
  the submenu has "Answer the Question…" instead.
- The shapes are characters in the label, because Wails cannot mark an item's picture as a
  template and a black one would be lost in a dark menu.
- The app's icon has simpler drawings for its small sizes: `wails3 task icons` renders them all,
  and the tray's, from the SVGs in `cmd/vmup-app/build` ([every size](screens/app-icon.png)).
- The icon is an outline with no VM running and filled with one or more. Its tooltip says the
  number, but Wails has no tooltips there on macOS.
- An item that cannot be used now is disabled by the system's own menu, never only painted grey,
  and a VM that is changing has no Start or Stop until it is done.
- A notification of the system says how an operation ended if the window is not in front: any
  failure, and a success after 10 seconds or more. Its words are those of the toast, which is
  there too when the user comes back. A click goes to the log of a failure, or else to the VM.
- macOS asks whether vmup may notify when the first operation starts, not at launch. There is no
  setting for it in vmup, since each system has its own.
- Without a bundle macOS has no notifications. The app then logs "would notify: …", also on the
  pretend cloud.

### Accessibility (vmup-3np.k9ay), packaging (vmup-3np.l0pk)

- Every control has a name that is unique within its group: "Show log of …", not "Log".
  `TestEveryControlHasName` checks that on each page and dialog. The helpers are in
  `speech.go`.
- VMs, pages and tabs are items of a named list, since only those tell which is chosen
  (macOS shows them as rows). Fields are described by their hint and problem.
- Toasts, refusals of a form and the end of an operation are announced. The output of a
  terminal is not: it would talk without end.
- The order of Tab is that of reading: sidebar, header, strip, page. Tab belongs to the
  shell in a terminal; the keys for the previous or next tab lead out of it, and the
  keyboard then goes to the tab gone to (`leaveTerminal`).
- A terminal is a text area with the lines in sight, the cursor and the selection. It is
  read 300 ms after the output rests (`termspeech.go`). To read further back, scroll.
- Input methods compose at the terminal's cursor, underlined, and only what is committed is
  sent. On macOS Option types characters (@ and | on many keyboards) and is not Meta;
  elsewhere Alt sends an escape first.
- Checked without a person: the tree and announcements in tests and, on macOS, the native
  elements, keys and composition of the running app from within it.
- Needs a person: listening with VoiceOver (lists, rows, terminal, announcements), and with
  Narrator or NVDA and Orca; typing with a Chinese, Japanese and Korean input method in a
  field and in a terminal, and where the list of candidates appears; dead keys.
- The title bar options for macOS are in `main.go`. Windows and Linux keep the system's
  title bar, and Search takes the whole top row.

## Keyboard

| | macOS | elsewhere |
| --- | --- | --- |
| Search or run a command | ⌘K | Ctrl+Shift+K |
| New VM | ⌘N | Ctrl+Shift+N |
| New terminal | ⌘T | Ctrl+Shift+T |
| Close the terminal, also one below the overview that has the keyboard, or else hide the window | ⌘W | Ctrl+Shift+W |
| Previous or next tab | ⇧⌘[ ⇧⌘] | Ctrl+Shift+Alt+[ ] |
| Go to a VM, in the order of the sidebar | ⌘1 to ⌘9 | Ctrl+Shift+1 to 9 |
| Find in the terminal | ⌘F | Ctrl+Shift+F |
| Only the terminal | ⇧⌘F | Ctrl+Shift+Alt+F |
| Refresh | ⌘R | Ctrl+Shift+R |
| Settings | ⌘, | Ctrl+Shift+, |
| Keyboard shortcuts | ⌘/ | Ctrl+Shift+/ |

Outside macOS plain Ctrl belongs to the shell. Shortcuts work while a terminal has the
keyboard, and not while a dialog is open. macOS needs the app's own menu bar (`menu.go`):
the standard one closes the window with ⌘W, also when a terminal is meant.

## Toolkit notes

What was learned about FluidUI (Wails v3.2.0) and is not obvious:

- `UI.Post` draws the window by itself: a terminal written to in a post was on the screen
  each time, in v3.2.0 and in v3.3.0-nightly.20261229. The spike had it otherwise, and
  `post` still calls `Invalidate`. Return true from `Update` after scrolling.
- A view with an `Update` is looked at 60 times a second unless its `NextUpdate` returns less
  than 0. The toolkit documents this, so it was not reported.
- Only the renderer can measure text. Names are measured in the first paint, kept, and the
  strip and page are then rebuilt once.
- A click is lost if its widget is replaced, or moves, between press and release, and
  nothing public says that the pointer is down. So `region` has its controls report
  presses (`watchPresses`), and `render` waits for the release. A new kind of control has to
  be added there. Rebuild only what changed all the same.
- New widgets have no size until the next layout, and a press misses them. `render` ends
  with a layout if it built any.
- Children of a scroll area shrink to fit unless they are `NoShrink`.
- A dialog finds its row of buttons by itself only if there is nothing else in the row, and
  without it Enter does not press the primary button. `openDialog` names the row.
- An ID made of a name of the user's needs a separator that no such name can have: a disk
  "data" with a button `disk-data-log` would clash with a disk "data-log". It is a dot.
- Options of a select need unique, nonempty values, or the whole page stays empty.
- An alert dialog holds only buttons. With a field in it, use a dialog.
- A terminal draws its focus ring outside its bounds. The boxes in `terminal.go` clip it,
  and the 2 px line replaces it.
- `UI.Focus` gives the keyboard; `FocusWidget` also shows the ring.
- The list of a command palette is at most 300 high, and what does not fit is cut without a
  sign of it.
- A window off the screen has no frame. Check what is near macOS's buttons in a real window.
- A select does not show the `Group` of its options. `titled` adds the titles as options of
  the kind `MenuLabel`.
- The selection in a field can be set only after the frame that gave it its text.
- A scroll area built anew starts at its top, and a layout may move it and report that as
  scrolling. `followLog` sets the log's place after the layout.
- The terminal wraps its answer to `CSI ? 4 m` in a DCS, which vim takes for typed keys.
  `fixReply` unwraps it.
- The terminal does not fit its columns and rows to its bounds, and has no keys to copy and
  paste. `fit` and `clipboardKey` do that.
- `BindOptions` does not work on a `ToggleGroup` or a `RadioGroup`.
- The terminal has no public way to read its text, only to copy a selection. `termglass.go`
  selects by sending it pointer events, with a clipboard of its own for the moment, and so
  finds text and opens links. While it does that the program's mouse modes are off and what
  the terminal answers is dropped.
- For the wheel the terminal sends one arrow per event, however far it moved, and only if the
  program set mode 1007, which few do. The glass over it does that instead. The modes come
  from `pty.Modes`, since the terminal does not tell them.
- The rows of a terminal are 21 high and the font's boxes 16. `WithTextEffect` stretches
  those characters. A new version of the toolkit may change the font: `boxInk` has its measures.
- Nothing posted runs while the window is hidden, and all of it does before the first frame
  after that. The terminal takes seconds for the output that can be waiting by then, so
  `writeOutput` spreads it over frames; otherwise the window stays blank meanwhile.
- `UI.AccessibilityTree` works without a window. The toolkit has no role for headings, does
  not announce toasts, and leaves the results of a command palette without a name.
- The terminal takes no part in input methods. With `TextInputSource` set, all typing comes
  through its session, without modifiers, and `Context` is called on each frame.
- On Windows the toolkit gives no text for Alt with a letter, so programs do not get it.
- A toaster shows three toasts and makes the others wait, also behind those that stay.

Reported to Wails on 2026-12-30, all still so in v3.3.0-nightly.20261229. When one is fixed
in the version we use, its workaround can go:

| What | Where | Our workaround |
|---|---|---|
| The reply to `CSI ? 4 m` is wrapped in a DCS | [issue 6927](https://github.com/wailsapp/wails/issues/6927) | `fixReply` |
| A click is lost if its widget is replaced during the press | [issue 6928](https://github.com/wailsapp/wails/issues/6928) | `watchPresses`, still needed for a widget that moves |
| The terminal does not fit its bounds | [discussion 6929](https://github.com/wailsapp/wails/discussions/6929) | `fit` |
| The terminal has no keys to copy and paste | [discussion 6929](https://github.com/wailsapp/wails/discussions/6929) | `clipboardKey` |
| No `BindOptions` for a `ToggleGroup` or `RadioGroup` | [discussion 6930](https://github.com/wailsapp/wails/discussions/6930) | none now; the spike used a `Select` |
| On Linux without a D-Bus session bus, setting the tray's icon or label panics | [issue 6941](https://github.com/wailsapp/wails/issues/6941) | `trayBus` |

## Not done yet

- Between 900 and 1359 wide, forms are one column of 640 with room to the right.
- Only macOS was looked at closely. On Linux the first frame is checked by CI, drawn in
  software. For Windows the app is only compiled.
- The sidebar has a fixed width and cannot be hidden except with Only the terminal.

- The pictures in `screens` from before the accessibility pass show lighter edges of inputs
  and buttons.
- The find bar shows one match at a time and does not mark the others.

## Taking the pictures

This repository is public. Take pictures only on the pretend Google Cloud, whose VMs are
invented, and look at each before committing it:

    cd cmd/vmup-app
    TMPDIR=/tmp/vmup-demo VMUP_SIZE=800x560 wails3 task fake THEME=dark OFFSCREEN=1 FAKE=many

Then drive the window over MCP. `FAKE` is `1` if left out, or `slow` (loading), `empty`,
`many`, `setup` (not logged in; logging in takes four seconds), `setup-fails` (the first
login fails) or `install` (no gcloud and no VMs). In terminals run only commands that show nothing of the computer, such
as `cal`; `ls -l` shows the user's name.

## Round log

Each round: build, take pictures of the screens by driving the real window, compare them
with the checklist (hierarchy, spacing, disabled states, status not by colour only, empty,
loading and error states, long names, focus, resizing, room for the terminal), change.
Rounds 1 and 2 were judged in light at 1040x700, round 3 added dark, 800x560 and
1600x1000, round 4, the last pass and round 5 all six combinations.

### Round 1: a structure

Before was the spike. A disabled Start looked like a paler active one, statuses were raw
("RUNNING"), the selected row had a black dot, there was nowhere for disks, files or
activity, and the terminal shared the page with the details.

Changed: the sidebar with machines and places, a page per machine with tabs, terminals as
tabs, the palette, forms, disks, activity, settings and setup; the warm palette with the
logo's purple; status as shape, colour and word.

| Before | After |
| --- | --- |
| ![](rounds/1-before.png) | ![](rounds/1-after.png) |

### Round 2: what the first pictures showed

- Cards were squeezed and cut off their last row; they no longer shrink.
- Tabs were cut ("Termi…") with room to spare; they are now as wide as their measured name.
- The terminal had a grey margin and a thick ring; now it reaches the edges.
- Settings was empty, setup off centre, and placeholders invisible in light.
- After pressing split, Enter in the terminal pressed split again; now the terminal gets the
  keyboard back.
- Shorter words: "Usually RStudio", "Open in browser", "Done in 2s."

| Before | After |
| --- | --- |
| ![](rounds/2-before.png) | ![](rounds/2-after.png) |
| ![](rounds/2-terminal-before.png) | ![](rounds/2-terminal-after.png) |

### Round 3: dark, small and large

- A copy was reported twice on Files, by the banner and by its row; the banner is gone there.
- Outline buttons nearly vanished in dark; they got the edge of the inputs.
- A failure was only on the VM's page; now it is in the sidebar too.
- Buttons beside fields were a few pixels off, and text buttons did not line up with cards.
- In a small window errors ran out of the banner, and the selected VM could be out of sight.

| Before | After |
| --- | --- |
| ![](rounds/3-before.png) | ![](rounds/3-after.png) |

### Round 4: use the room

- A large window left a third of itself empty beside two columns; from 1360 there are three.
- With two terminals it was hard to see which has the keyboard; a line on top shows it.
- A terminal that ended looked alive; it now says so and can be opened again.
- This computer had two buttons for a new terminal; now one.

| Before | After |
| --- | --- |
| ![](rounds/4-before.png) | ![](rounds/4-after.png) |

### Last pass: all six combinations and the real window

- The contrast test found red on the dark selected row at 4.25; the accent is darker now.
- Destroying a VM asked for its name in a kind of dialog that cannot hold a field, so
  nothing appeared; it is another kind now.
- ⌘W closed the window and all terminals through macOS's standard menu; the app now has
  its own.
- The selected VM in a long list was scrolled to but not drawn there until the next change.

### Round 5: a review of the pictures

The structure, tokens and tone stayed. Eight points:

1. **The top row held only Refresh.** The row has to stay on macOS, where the window's buttons
   are in it. Search moved up beside them and Refresh went to the title of Machines, so the
   list starts one row higher. Off the screen the buttons are missing, which made the row look
   empty; the pictures now have rings in their place. A real window then showed Search touching
   the green button, so it starts further right and the narrow sidebar is 4 px wider.
2. **A large window was empty below the overview.** A running VM now has its terminal there,
   since that is what a large window is for. A strip of recent activity was the other choice;
   it would mostly say "Start" for a running VM, but it is what can be said about one that is
   not running, so it is used there. 1040x700 has its two columns as before.
3. **VMs in order of name.** They are in groups now, running and changing ones first, with
   counts. The selected VM is scrolled into sight when it changes groups.
4. **"Go to" with nothing under it.** The group was not empty: the list ended right after its
   title and its items were below the edge. The height is now computed so that this cannot
   happen, and `TestPaletteShowsNoBareTitle` checks it.
5. **Banner and toast at once after a login.** Toasts say what has happened ("Logged in to
   Google Cloud", "Started training"). While the banner is there it says it, and there is no
   toast; the toast is for the last login, when the banner goes.
6. **Forms at the left of a wide window.** Two columns from 1360, for New VM, Edit VM, Settings
   and Files. Not centred; the reasons are in [layout](#layout).
7. **Three verbs for tunnels.** Open and Close on the rows and one switch, Open all or Close
   all, in the title. "Open in browser" is now "Browse". Opening or closing a single tunnel is
   new in core.
8. **Disabled and colour, checked on every picture in both themes.**
   - Disabled buttons are flat, without edge or shadow, beside enabled ones with both: Start
     while starting, Save and Change… in Settings, Destroy VM before the name is typed.
     Disabled text buttons (Attach…, Edit…) and menu items are grey against near-black or
     near-white. The menu of a stopped VM had no picture; it has one now (`menu-stopped`).
   - Every status has a shape and a word: VMs, tunnels (an open one had only an
     icon and now says Open), operations, "1 running" and "Failed" at Activity, ended terminals.
   - The tray had one sentence; it has a table of shapes and words now.

| Before | After |
| --- | --- |
| ![](rounds/5-before.png) | ![](rounds/5-after.png) |
| ![](rounds/5-form-before.png) | ![](rounds/5-form-after.png) |
| ![](rounds/5-palette-before.png) | ![](rounds/5-palette-after.png) |
