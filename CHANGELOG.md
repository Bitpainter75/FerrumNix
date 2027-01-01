# Changelog

## Unreleased

- Plugins: after an update of a plugin and FerrumNix together, its page no longer says for up to a minute that it could not be loaded.

FerrumTix (the plugin for servers):

- The list of servers shows CPU and memory as rings with the current value, each with a curve of the last three hours. CPU was not in the list before.
- The same rings and curves are on the page of each server under "Overview" and on its tile in the overview of FerrumNix. The tile now shows CPU as well, unless you chose yourself what it shows; then tick "CPU" at the server under "Overview tile". The tile needs this version of FerrumNix and the matching FerrumTix.

## 0.9.29

- Music, books and contacts: a strip beside long lists jumps to a letter, or to a year where the list is sorted by year or date. Tap a letter or drag along the strip; a bubble shows where you are. It follows the sorting, in both directions, and stays away from short lists and from lists sorted by rating, plays or length. Lists from Lyrion have it too, except when sorted by "Recently added".
- Music: long lists have their full length right away. Jumping or scrolling to the end loads only what you see instead of everything before it.
- Music: albums sorted by "Recently added", and the list of that name, start with the newest albums. They showed the oldest first.
- Music and books: names with accents are sorted with their base letter, so "Ärzte" is found under A and no longer after Z.
- Contacts: names in Cyrillic or Greek letters get their own headings.
- Contacts: select several at once, with the box in front of a contact, with Ctrl and Shift, or on the phone with a tap once one is selected. Selected contacts can be deleted, moved to another address book, exported as a vCard file, or added to and removed from groups together.
- Contacts: merge contacts. A preview shows the result before anything changes. Numbers, addresses, groups and notes of all of them are kept; where name, company, birthday or photo differ, you choose.
- Contacts: a "Duplicates" page finds contacts with the same name, email address or phone number, also when the number is written differently. Clear ones can be merged in one go, and "Not duplicates" hides a suggestion.
- A new page starts at the top. Opening an album, a folder, an artist or another section from far down in a list kept the scroll position before, which on the phone ended at the bottom of the new page. Going back returns to the place in the list you came from, and reloading keeps it too.
- Documents, files and books on the phone: the selection circle only selects. The details no longer open over the list with every selection; "Details" (the i) in the selection bar opens them, and they close again when you select something else.
- Account: changing the password, passkeys and recovery codes are now together on one page, "Sign-in and security", each in a section that opens with a click. The account menu is shorter by two entries; "Devices and app passwords" stays a page of its own. Existing links still lead to the right section.

## 0.9.28

- Shopping list: only the circle ticks an entry off. A tap on the name or picture opens the entry instead. On tiles the circle is in the top right corner.
- Shopping list: nutrition facts, allergens and ingredients are shown right in the entry. Products created by hand can get them too: scan or type the barcode at the product, or use "Look up details online". Your own details stay, only gaps are filled.
- Shopping list: the source below the nutrition facts is now one short line. The advice to trust the packaging with allergies appears only where allergens or ingredients are listed.
- Shopping list: the store of a product is saved without a price too. Until now a store chosen without a price was dropped without a message.
- Overview: a "Shopping list" tile shows all lists with open entries. Tick them off with the circle, tap a name to open the entry, and add what is missing right there, also without a connection. Switch it on under "Customize".
- Share links: a link to a folder can now accept files ("Allow uploads"). People without an account add new files on the shared page, by button or by dragging; they cannot change, replace or delete anything. You set how much may arrive in total (1 GB by default), see the usage under "My shares", and get a notification when files have arrived.
- Music on the phone: lists of tracks fit the screen, with title and artist below each other, and the column headings match the rows. The list was too wide before, which also made the player bar stick out past the screen, for example after turning the phone.
- Music on the phone: the head of an album is compact. Title and rating stand beside the cover, and below them one row with "Play", "Shuffle", the queue and a menu with everything else, so the tracks start right away. Track names get the full width, with the stars below them. Playlists and albums from Lyrion got the same row.
- Contacts, calendar and bookmark sync: a wrong password entered once on a device no longer locks it out for 15 minutes. Apps such as DAVx5 ask about a dozen times during setup, and each request counted as a failed attempt. The same wrong password now counts once; different ones still lead to the lock.
- Installed app on Android: the logo is larger, and the area behind it takes the color of the logo's own edge instead of black. This also applies to your own logo.
- Documents on the phone: in the dialogs for selected documents, the list of correspondents stays visible when the on-screen keyboard opens. It stayed behind the keyboard before. The same goes for other fields with a suggestion list in a dialog.

## 0.9.27

- Shopping list: a new section for shared shopping lists. Everyone in a household sees the same lists and ticks off what is in the basket; a list can also be private or shared with single accounts outside the household, who then see only that list. Works without a connection in the shop, and changes are synchronized afterwards.
- Shopping list: your household's own products with photo, brand, size, note and price. Scan a barcode to find a product again; unknown ones are looked up in the free databases of Open Food Facts (name, brand, size, picture, nutrition facts and allergens). Only the server asks and only the barcode is sent. This can be switched off per household and in the settings.
- Shopping list: prices are kept per product and store, with their history.
- Shopping list: tell the others that you are going shopping or that the list is ready. Administrators can switch the section on and off per account like all others.
- Offline: opening or reloading the app while the server cannot be reached shows the stored app again instead of a network error of the browser.

## 0.9.26

- Music: whole lists can be played, in order or shuffled. "Play" and "Shuffle" now stand above every list of tracks: all tracks, an artist, a genre, a year or decade, your favorites and the other lists under Discover. In "Tracks" the search word, the filters and the chosen sorting count. Both are also in the context menu (right click, long press) of artists, genres, years and decades. Up to 5000 tracks go into the queue; with more, "Shuffle" picks from all of them anew each time.
- Music: a long queue opens quickly, because only the visible part is drawn.
- Music: "Shuffle" chosen while a Lyrion device was selected plays the whole list in this browser instead of continuing in order from a random track.
- Mail, Files, Documents and Bookmarks: the checkboxes in lists are easier to hit. The whole left edge of a row now belongs to the checkbox, so a click just beside it no longer opens the entry and loses the selection. Shift and a click on a checkbox selects everything in between.
- Calendar and contacts on phones and other devices: requests and calendar files nested absurdly deep are refused, and searches that exclude a word return the right events.
- Files: the two-pane view no longer loads the same folder over and over in the background. This kept the browser and the server busy as long as the view was open.
- Files: moving or filing files while a folder is being read in no longer makes them disappear from the search until the next pass.
- Documents: administrators can turn an existing rule of their own into a shared one and back. Until now the checkbox was shown while editing, but not saved.
- Documents: testing a rule says when the inbox of the document does not use it. In shared inboxes only shared rules apply; the page "Inboxes" and the rule form now say so.
- Watch: leaving the page marks the entries you saw in the list as seen. What arrives after that is highlighted on the next visit.
- Watch: new versions are noticed for projects that always publish the newest release under the same tag, such as "latest". The notification, the list and the folder per version then use the name of the release.
- Watch: when a project replaces the files of a release with a new build, matching files with a new name are downloaded and reported.
- Watch: your own download links. A watch can now download files from any public address when something changes, for projects that announce a version on GitHub but keep the files elsewhere, and for watched pages. `{version}` and `{tag}` are filled in, `*` in the file name finds the file in the server's directory, and for pages a pattern such as `*linux*.zip` downloads newly added links. "Check links" shows the finished addresses and whether the files are there. If a file is not there yet, or a fixed address still holds the old one, FerrumNix keeps trying for six hours.
- Watch: taking over a file name as a pattern also replaces the build number behind the version, so "app-1.0.6-1-amd64.deb" becomes "app-*-amd64.deb" and fits the next build.
- Updated components: text recognition (OCRmyPDF 17.16), notifications to other services, and the editor and comparison in the interface. The first text recognition after the update takes a few seconds longer, once.

## 0.9.25

- Files: "Compare" in the selection bar and the context menu compares two files or two folders, also from different areas; in the two-pane view also one entry from each half, with a button in the key bar. Two text files appear side by side with the differences highlighted, arrows between the sides take over a section to the left or right, both sides can be edited with write access and saved separately (Ctrl+S saves the side you typed in, with versions and the usual question if someone else saved in the meantime). Other files show size, date, dimensions and a preview side by side, and whether the contents are identical (checked by checksum). Each side can be moved to the trash.
- Files: comparing two folders shows both trees in two columns with "only left", "only right", "identical" and "different" (by size and time, or with "Compare contents" by checksum), filters for all, differences and either side, copying to the right or left (existing entries are replaced after a question, the old version goes to the trash) and deleting on either side. Afterwards only the affected part is compared again. A double click on a text file opens the file comparison; Back returns to the folder comparison as it was.
- Files: on the phone two text files are shown one below the other with buttons to take over each difference, and the folder comparison is a list with the actions in a menu.
- Files: the version history is now a page of its own, "Versions", opened from the clock icon in the editor, from the context menu, from the details panel (with the number of versions) and from the More menu of a wiki page. A version and the current state appear side by side in the same view as the file comparison, with arrows to jump between differences. An arrow takes a single section from the version over into the current state, which can also be edited with write access and is saved as usual (a new version, with the question if someone else saved in the meantime). "Restore" still brings back a whole version, and a version can be downloaded. Any two versions can be compared with each other, both read only. Office files are compared by their text, read only; other files such as diagram pictures show size, account, checksum and both pictures. On the phone both states are shown one below the other.
- Security: updated libraries for unpacking CB7 comics; a prepared file could make FerrumNix use a lot of memory or stop.
- Security: prepared CB7 comics and M4A files could stop the whole of FerrumNix, even if they only lay in a folder. Such files are now recognized and skipped.
- Files: moving to another area no longer loses changes made in the meantime. Only what was copied and has not changed since is removed from the old place; whatever changed or was added stays there, and a message says so.
- Files: the same applies when moving from a server into your files in the two-pane view; symbolic links on the server are no longer deleted along the way.
- Mail: changing the sender while writing no longer touches the wrong mailbox. The old draft is removed from, and the answered mail is marked in, the mailbox it belongs to.
- Mail: if a draft cannot be saved when closing, the compose window now stays open and says so instead of losing the text.
- Passwords: entries saved on a device that did not yet know a renewed group key could become unreadable. The key is now refreshed automatically and the entry is saved correctly.
- Office: Ctrl+S inside the editor, and the editor's own save button, now save the file, including text or a cell you are still typing in.
- Backup: thinning out a plan no longer deletes archives of another plan whose name starts the same way, when both use the same repository.
- Backup: two plans that both include FerrumNix itself no longer disturb each other's copy of the database. The second one waits until the first has read it.
- Mail fetching: with "mark as read", fetching no longer stops after 100 mails. A different mail that reuses the ID of an earlier one is filed instead of being dropped.
- Mail: mails that another program marked as deleted are never removed along the way, and on older mail servers moving no longer loses a mail when copying it fails.
- Mail: closing a draft waits for attachments that are still uploading, and finished uploads are always kept in the draft.
- Documents: filing, renaming, editing or deleting a document while its text is being recognized no longer loses its details or brings back the old file.
- Calendar: changing all events of a series, opened from a later date, applies only what you changed. Earlier events, exceptions and events changed one by one stay, and moving the series to another day takes the repeat rule along.
- Calendar: "this and following" keeps later exceptions and the total number of events.
- Calendar: repeat rules from other programs that the form cannot show are kept exactly as they are.
- Contacts: editing keeps fax and preferred markers, labels of your own and other details. Birthdays without a year from Apple devices no longer show 1604.
- Contacts: switching to another contact asks before discarding changes, and a photo that cannot be saved no longer creates the contact a second time.
- Files: in the two-pane view, after switching to another server or folder, actions can no longer hit the entries of the previous one. The question before deleting names the server.
- Wiki and text editor: leaving a page with unsaved text now asks first, and text can no longer end up in another page.
- Office and diagrams: changes made while saving stay marked as unsaved.
- Offline: reading positions and highlights made offline survive an expired session, and an older position no longer overwrites a newer one from the same device.
- Lyrion: mirroring favorites no longer moves files to the trash that were already in the folder.
- Diagrams: draw.io 32.8.8. Office previews: Euro-Office 9.3.10. Other libraries of the server and the interface are up to date as well.
- Passwords: when the vault locks, open entries, menus and questions close. What you were typing comes back after unlocking.
- Passwords: an interrupted import continues without duplicates, attachments that could not be uploaded are reported, and changes from another device are no longer overwritten.
- Passwords: the actions in the context menu of an entry work again.
- Compare and versions: unsaved changes are no longer lost through a search, cancelling or deleting one side. Deletions that failed are shown, and a folder comparison refreshes when you return to it.
- Files: text files keep their Windows line endings when saved.
- Files: files with the same name arriving at the same time no longer replace each other.
- Files: covers are shown for more FLAC files.
- PDF editor: it stays open after exporting pictures, saving a selection or splitting.
- Documents: bulk actions apply to the documents you were asked about, and tags added quickly one after another are all kept.
- Documents: entries are kept when a network share is not mounted or many files are missing at once.
- Documents: broken .eml files in an inbox no longer keep the others waiting.
- Mail fetching: a mail is filed completely or not at all, so there are no more "(2)" copies after an error.
- Calendar: document links in invitations work without a public address in the settings, and saving again after a warning no longer creates the event twice.
- Calendar: changes from two devices at the same moment no longer overwrite each other, and changing "this and following" is saved completely or not at all.
- Watching: files added to a GitHub release up to six hours after it was noticed are downloaded too.
- Shared links and published pages: visitors with the right password no longer lock the link for others.
- Music: a removed title no longer plays on, and choosing a Lyrion device no longer changes your saved position and volume.
- Bookmarks: importing very large files takes seconds instead of minutes.
- Photos, books, bookmarks and the sticky note: fixes for lost input and missing messages.
- Diagrams: the editor now also speaks Czech, Finnish, Norwegian, Turkish, Indonesian and Russian.
- Security: addresses behind several proxies are read correctly, and a forged header can no longer open the back channel of the plugins from outside.
- Docker: the compose templates give FerrumNix 60 seconds to stop, so a running backup ends cleanly. Please add `stop_grace_period: 60s` to your own file.

FerrumTix (the plugin for servers):

- Automatic updates no longer start projects or containers that you stopped.
- The automatic restart after updates waits while FerrumNix is running a backup, also on the Proxmox node below it. If that takes too long, the restart is skipped and you get a message.
- Updated libraries.
- Compose projects started with their own env file or project folder keep them when updated, started or restarted. If one is missing, nothing is started and the message names it.
- Backups, clones and updates may take longer than two hours or lose their connection without being reported as failed.
- Snapshots cannot be deleted while DSM does not say which ones replication still needs.
- The containers of FerrumNix and FerrumTix can no longer be stopped or removed from the page.
- A full disk no longer empties a compose file when saving.
- The Docker page opens faster.
- Leaving the page during a check no longer shows a server as offline.

FerrumFix (the plugin for downloads):

- Security: updated libraries for unpacking 7z archives; a prepared archive could make the plugin use a lot of memory or stop.
- 7z archives are now checked while unpacking. A damaged archive or a wrong password no longer counts as success, so the archive is not deleted. If a package has several archives, they are deleted only after all of them have been unpacked.
- "Pause all" no longer resumes links that you paused one by one.
- A queue that could not be saved, for example on a full disk, is saved again later. Stopping the plugin no longer counts as a failed attempt.
- Pausing or removing a package no longer starts its waiting links.
- Downloads resume only if the file on the server is still the same; otherwise they start over.
- A server that stops sending no longer blocks a slot forever.
- Removing the last failed link lets the package finish and unpack.
- Damaged RAR archives are reported as damaged, not as a missing password.
- Missing write permission and disk errors get their own messages.

## 0.9.24

- Documents: text recognition can additionally read Czech, Finnish, Norwegian, Turkish, Indonesian and Russian; administrators turn them on in the settings.
- Accounts: the hint when deleting an account names the area "Former <name>" in the language of the interface instead of always in German.
- Music: "Random albums" use small tiles again, as before 0.9.23, independent of the chosen tile size, so they stand apart from the other albums. The row is filled with as many of them as fit side by side.
- Shared links: the page of a shared link shows the name, logo and accent color set for the installation, also in the browser tab, instead of the FerrumNix defaults.
- Photos: the large view has a "Details" button (i, or the key I) with everything about the photo: folder, resolution, file size, format, date taken, camera, lens, aperture, shutter speed, ISO, focal length, keywords and colour label. On a computer they open as a panel at the right edge, on the phone as a sheet from the bottom, which you can also open by swiping up on the photo. They stay open while you browse. The same button shows the details of pictures and videos in Files.
- Photos and Files: in the large view of a picture, arrows for the previous and next picture are now shown on the phone too; swiping still works. The bars and arrows fade out after five seconds without moving the mouse instead of two and a half, and not while the details are open. On the phone they no longer fade out on their own; a tap on the picture hides and shows them.
- Languages: the interface is now also available in Czech, Finnish, Norwegian (Bokmål), Turkish, Indonesian and Russian, chosen under Account, Language or taken from the browser (also "no" and "nn" for Norwegian). Folders and files FerrumNix names itself, such as the inbox, the first calendar or the pinboard note, get the name in the language of the account. Document dates are recognized with the month names of these languages (also "3. března 2026", "3 сентября 2026", "3 Şubat 2026") and with labels such as "Datum vystavení", "Fatura tarihi" or "Дата счёта", and dates written as "1. 4. 2026". The translations were made by machine and have not been checked by native speakers; corrections are welcome. The manual, notifications on the phone and the spell check in Office stay in German and English.
- Mail: "Create event" recognizes dates with month names in all languages of the interface, not only German and English (such as "3 de diciembre de 2026", "3. prosince 2026", "3 декабря 2026", "3 Aralık 2026"), and times such as "à 14h30", "alle 14:30", "kl. 14.30", "klo 14.30" or "в 14:30". Reply and forward prefixes of other languages are removed from the title, and lines such as "Lieu:" or "Место:" fill in the location.

FerrumFix (the plugin for downloads):

- Videos: with yt-dlp set up, links to known video portals and media libraries (YouTube, Vimeo, ARD, ZDF, arte, 3sat, ORF, SRF and others) now go straight to it. Before, a service such as Real-Debrid that has the portal in its list was asked first, and the link kept waiting with "not available right now".
- Videos: links to media libraries whose address ends in .html are loaded as a video now instead of saving the web page.
- Videos: for YouTube the sound is always saved as an MP3 next to the video as well, with the title and, if YouTube names one, the artist. It is made from the best sound track the portal offers, at the highest variable bit rate. If that fails, the video is kept and the entry says so.
- Videos: without yt-dlp, a link to a video portal that no service can load now says that yt-dlp is missing.
- Videos: without a name of your own, a package with a single video gets the title of the video as its name, and the folder is named after the portal, instead of "watch".

## 0.9.23

- Photos: a photo (HEIC or JPEG) with a short MP4 video of the same name in the same folder is now one Live Photo entry too, as with MOV. The video has to belong to the photo (same identifier from the iPhone) or be at most 5 seconds long; longer videos stay entries of their own. Photos read earlier are checked again in the background.
- Photos: "Show file type" under View puts the extension of each file at the top left of its tile, such as JPG, HEIC, NEF or MOV, next to the other marks ("NEF +JPG", "HEIC Live"). It is off by default, and your account remembers the choice on every device.
- Photos: photos can be rotated in steps of 90 degrees, with "Rotate" in the selection bar, the button next to it for the other direction, the context menu of a tile, the buttons below the large picture, or the keys R and Shift+R. Tiles and the large view then show the photo the right way up, also when zooming. With several photos each one turns on from its own position. The file itself is not changed: the rotation is kept for your account only and shows only in Photos; Files, downloads, sending and share links give the original. Videos cannot be rotated.
- Music: "Random albums" now shows exactly one full row, as many albums as fit side by side at the current window width and tile size (fewer on a phone), instead of always eight. Changing the window or tile size keeps the same pick and only shows more or fewer of it.

FerrumFix (the plugin for downloads):

- Videos: links to video portals and media libraries (ARD, ZDF, arte, 3sat, YouTube and many more) that lead to a web page are now loaded with yt-dlp, if you put yt-dlp into the folder tools in the data folder of the plugin yourself (yt-dlp_musllinux, on ARM yt-dlp_musllinux_aarch64, from the official releases). FerrumFix never ships or downloads it. Without yt-dlp everything stays as before.
- Picture and sound are always loaded together and joined into MP4, or MKV where the formats need it. If only a picture without sound or only sound is available, the download fails with a clear message instead of saving a silent file.
- Videos run as ordinary entries of the queue with progress, pause, resume and remove; the file is named after the title of the video. Videos protected by DRM, sign-ins, country limits and checks against bots are reported clearly.
- Settings: the new section "Videos (yt-dlp)" shows whether yt-dlp, ffmpeg and Deno were found, their versions and the expected folder. A file that is not executable can be allowed to run with one click. Without Deno it points out that YouTube may be limited.
- The container image now contains ffmpeg (unchanged Alpine package).
- Handbook: section "Videos" in the chapter Downloads, with how to set up yt-dlp and Deno.

## 0.9.22

- Inbox: with several documents selected, the details panel now has "File" at the same place as for a single one. Above the button you see the target folders with the number of documents, and what stays in the inbox and why. Each document uses its own storage path, and suggested tags are added unless you dropped them. Whatever was not filed stays selected, otherwise the next document is selected.
- Inbox: "File" in the selection bar shows the same preview and does the same. It files the details as they are shown; a field you cleared stays empty.
- Inbox: "Sort" orders an inbox by arrival, document date, title or correspondent, on cards and on tiles, and each account keeps its choice. The newest arrivals now come first; the time of arrival is shown with each document. A new filter narrows the inbox to what arrived today, in the last 7 days or earlier.
- Documents: All documents can be sorted by arrival as well. Sorting by date from oldest to newest works now; before, the list always started with the newest.
- Documents: with tiles on a computer, the details panel no longer repeats the preview.
- Navigation: the bottom bar on the phone can have its own entries. Under Account, Navigation, "Bottom bar on the phone", choose "Own selection" and pick one to four entries in your own order, including ones hidden in the main menu. The main menu does not change. Without your own selection, everything stays as before. "Reset main menu to default" leaves the bottom bar alone.
- Navigation: the inbox of Documents can have its own entry in the main menu. It is off by default; switch on "Show" for "Inbox" under Account, Navigation, or pick it for the bottom bar on the phone. It opens your personal inbox, and if you can read several inboxes, you switch between them at the title. The number of new documents then is at the inbox instead of Documents.
- Photos: a click on the selection circle of a tile selects the photo instead of opening it. The circle is now at the top right, as in Files and Documents, and on the phone it is always visible, so you can select without a long press. The heart is at the bottom right, and the marks for videos, Live Photos and RAW with JPEG are at the top left, so nothing overlaps, even on the smallest tiles.
- Photos: on the phone, a tap on the corner of a photo no longer makes it a favourite by accident.
- Photos: you can delete photos now, from the selection bar, the context menu and the large view, or with the Del key. Everything that belongs to a photo in the same folder goes with it: RAW and JPEG or HEIC, the video of a Live Photo, and XMP files (photo.xmp and photo.cr2.xmp). An XMP file that another picture of the same name still needs stays. You are asked first and see how many photos and files it is. Everything goes to the trash; after restoring, favourite, stars, label and keywords are back. In the large view the next photo follows.
- Photos: after deleting or hiding photos, the timeline stays where it was instead of jumping to the top.
- "Show in folder" now selects the file and scrolls to it, in grid and list and with two panes. This works from Photos (now also below the large picture), Documents, Books, Music, finished conversions, downloads in Watch, My shares and the wiki. Search results in Files have it in their context menu.
- Filters and search now stay when you reload the page or take a detour through another section, also through the bottom bar and the drawer on the phone. This works in Photos, Files, Documents, Books, Music (with Lyrion), Bookmarks, Watch and Contacts; in Documents the selected saved view comes back too, with the filters you changed in it. Click the icon of the section you are in to reset everything and start from the beginning. Links that lead to one thing, such as a notification, "Show all" in the overview or "Show in folder", show exactly that, without old filters.
- All of this is kept in the browser tab only, until you close it or sign out, and never on the server. In Files, the folder you had open is not kept. Mail and Passwords are left out.
- Active filters and the search word now show in a row above the list in Photos, Books, Music, Bookmarks, Watch, Contacts and the search in Files, also on the phone. Each can be removed on its own, "Clear filters" removes all of them. An empty list says when a filter is the reason and offers to clear it. In Documents, "Clear filters" in a saved view now leads back to all documents.
- Opening a search result from the overview shows the file, without a search in Files on top of it.
- Books: damaged or manipulated comics (CBR, CB7) that would unpack endlessly are stopped now and no longer hold up other comics.
- Enter now always confirms a question that has just opened; before, it could open the entry you had clicked last.
- Trash: if the database cannot be written while you delete or restore something, the file now goes back to where it was and you see an error. Before, it could end up in the trash folder without showing in the trash. The same applies if FerrumNix stops in the middle of it: the file then shows up in the trash. Files lost this way earlier appear in the trash as "Recovered ..." for the full retention time, except in mounted server folders.
- Books: comics in 7z format (CB7) that ask for more than 512 MB of memory for unpacking are refused now, as RAR comics already were.
- Signing in: when a different account signs in after someone signed out in the same browser tab, the page now starts afresh. Before, saved views, private tags and other names of the previous account could stay visible until the page was reloaded.
- Signing out: music stops when you sign out or the session ends, and the queue is saved to your account first. It can no longer end up in the account that signs in next. A Lyrion player keeps playing.
- Esc in a question or dialog closes only that one. Before, the photo in the large view closed as well, and in Files the selection was lost.
- Languages: Dutch, French, Spanish, Italian, Portuguese, Polish, Danish and Swedish are complete again. Subscribed calendars, plugins and notifications to other services were still in English there.

## 0.9.21

- Documents: you can file from the tiles of an inbox now. With one document selected, the details panel shows where it will go, the suggested tags and storage path to take over, and "File"; after filing, the next document is selected. A duplicate offers "Compare" instead. The cards work as before.
- Documents: with several documents selected, you now see what they already have. "Tags" in the selection bar is one dialog for adding and removing: each tag shows whether it is on all or on some of the documents, and only what you change is saved. Correspondent, document type, date and storage path open with the common value, or say "Different" and list the values. The details panel sums up the selection and leads to each of these dialogs. Suggestions in the inbox are shown separately and can be applied along with new tags.
- Documents: after a change to more than 200 selected documents, all of them stay selected.
- Documents: each document can carry a note of several lines, in the details panel and on the inbox card. A small icon in the table, on tiles and on cards shows that there is one, and search finds it. Everyone who can see the document sees the note; the file itself stays unchanged.
- Documents: the filters for correspondent, document type and tags now offer "Without correspondent", "Without document type" and "Without tags", in the inboxes, under All documents and in saved views. In an inbox, a suggestion counts as set, so these filters show the documents that still need your attention.
- Documents: when no date can be found in a document, its name or a year folder, the inbox now takes the date of the file itself, for mails and their attachments the date of the mail. The inbox card says so. If you leave the date empty, storage paths use the date of the file for year, month and day instead of the day it arrived. Documents you have already filed stay where they are.
- Photos: a Live Photo from an iPhone (a HEIC or JPEG and a short MOV with the same name in the same folder) is one entry with the badge "Live". "Live" in the large view plays its video. Favourite, stars, label, keywords and download apply to both files. An ordinary video that only happens to have the same name stays an entry of its own.
- Photos: "Hide" in the selection bar, below the large picture and in the context menu takes photos out of the timeline and all other views of Photos. You find them under Discover, "Hidden", and can show them again there. This is only for your account and no protection: in Files and for other accounts the photo stays visible.
- Photos: "On this day" under Discover and in the filter menu shows all photos and videos from today's date, across all years, with their number next to it.
- Books: comics as CBR (RAR) and CB7 (7-Zip) open in Books and in the file viewer like CBZ, with cover, details from ComicInfo.xml, reading position and offline reading. The file itself stays as it is. Comics with a wrong extension, such as a .cbr that is really a ZIP file, open as well. Password-protected archives do not open.
- Books: comics whose pages end in capital letters (PAGE01.JPG) or whose file name ends in .CBZ open too.
- Selecting several entries with Ctrl: if the mouse slipped a little during the click, the selection was lost (Documents) or the entry was not added (Files, Bookmarks, Mail). The entry now joins the selection. Ctrl+click on the gap between two entries no longer clears the selection either.
- Plugins: the pairing dialog and the handbook now say that the page of a plugin runs with the rights of the signed-in account. Only pair plugins from a source you trust.
- Share links: when an administrator turns them off, "Share link" no longer appears anywhere: not in Files, Documents, Photos and the file viewer, nor as a checkbox for the document in invitations. My shares says that links are off; you can still see and revoke your links there.
- On the phone, the mark "In inbox" in the list of documents is only as wide as its text.

FerrumFix (the plugin for downloads):

- "Add links" is an entry of its own on the left.
- Link protection services with a captcha, such as keeplinks.org or filecrypt.cc: such a link waits to be solved instead of failing. "Solve in the browser" opens the page; after the captcha, the bookmarklet "To Downloads" (under Add links and at the waiting link) collects the links of the page and puts them in place of the protected link, in the same package. Links of hosters your services know are preselected. Without the bookmarklet, paste the links at the waiting link.
- A link that leads to a web page instead of a file no longer ends up as a finished download of that page; it fails with "a web page, not a file".
- "Access denied (403)" instead of "http_403"; for a link loaded directly while hoster accounts are set up, it adds that no configured service knows this hoster.
- Handbook: a chapter of its own, "Downloads"; F1 on the downloads page opens it.
- Each attempt at a hoster service, each download and each extraction now leaves a line in the diagnostic log of FerrumNix with the service, the result, an error code and the duration, never with an address or a file name. This helps to find out why a download fails.

## 0.9.20

- Plugins: the list of allowed networks can be changed from anywhere again, for example to add another network while you are away. FerrumNix now always asks for a fresh code from your authenticator app before it changes the list. Everything else on the Plugins page still only changes from the allowed networks.
- Security: a specially prepared office document could show pictures from elsewhere on the server in its thumbnail, for example from another account, if the attacker knew their exact path. The tool that draws thumbnails can now only open the document itself and what it needs to draw it.
- Thumbnails of office and text files were missing in installations that use the standard data folder, and fonts of your own did not reach the office editors there. Both work now.
- Security: a calendar entry that repeats every second or minute, or many times a day, could keep the server busy for minutes. Such entries are no longer accepted, up to 96 times a day is fine.
- Calendar: subscribed CalDAV accounts send their password over an unencrypted address (http) only within the home network. Elsewhere, enter the address with https.
- Share links: each visitor can run two ZIP downloads per link at the same time, so that a large folder cannot tie up the server.
- Plugins: the rights of a plugin now say clearly that where it connects to is its own statement; FerrumNix does not enforce it.
- Passwords: "Group" and the trash icon of an entry looked like plain text next to the other buttons. They are proper buttons now.
- Plugins: the page of a plugin is titled like its entry in the navigation.
- Plugins: a plugin with several entries in its navigation gets a list of them on the left of its page, like the pages of your account.
- Plugins: when a new version of a plugin asks for more rights, administrators get a notification in the bell, and the page of the plugin says that it waits for approval. Before, this only showed under Settings, Plugins, and the plugin kept running in its previous version without a word.

FerrumTix (the plugin for servers):

- In FerrumNix the plugin is now called "Servers" ("Server" in German), in the navigation, on its page and under Settings, Plugins. FerrumTix remains the name of the container image.
- A server that accepts the connection and then stops answering no longer holds up the monitoring of all others.
- After ten wrong pairing codes the plugin accepts none for a minute.
- Plugin interface documentation: corrected who decides where the notifications of a plugin go. Each account chooses that for itself.

FerrumFix (new plugin, a download manager, 0.1.0):

- In FerrumNix it appears as "Downloads"; FerrumFix is the name of the container image.
- Packages of links: paste any text, the links in it are loaded into a folder of their own. Several at the same time, with a speed limit, pause and resume.
- Links of hosters are loaded through your accounts, other links directly.
- Interrupted downloads continue where they stopped, also after a restart; failed ones are retried.
- ZIP, 7z and RAR archives, also split into parts and with a password, are extracted afterwards; a list of passwords is tried one after the other.
- A tile in the overview and notifications when a package is done or failed.
- Accounts at hosters are entered on the page Hosters of Downloads: Real-Debrid, AllDebrid, Premiumize.me, TorBox, Debrid-Link, 1fichier and Rapidgator. Each is checked with the service first, stored encrypted by FerrumNix and never shown again.
- Links go to the services in an order you choose; if one fails, the next one tries.
- Pages of their own for active and finished downloads; finished entries can be removed from the list one by one or all at once, the files stay.

## 0.9.19

- Notifications in the bell can be removed: one by one with the cross (or the context menu), or all at once with the trash icon at the top of the list. Before, they could only be marked as read.
- Files: folders in the tree on the left have a context menu (right-click, on the phone press and hold) with everything the list offers for a folder, plus creating and uploading right into it. Renaming or deleting the folder you are in takes you to its new place or the folder above.
- Files: a right-click on the empty space of a folder offers everything behind "New", plus select all, permissions and refresh, also in both halves of the two-pane view.
- Phone: after press and hold, lifting the finger could trigger the menu entry that had just appeared under it. This is fixed wherever press and hold opens a menu.
- Installed app: the icon had a wide margin on the phone. The logo now fills as much of it as a round or rounded home screen shows, on Android and on the iPhone. Android takes over the new icon by itself after a while; on the iPhone remove the app and add it again.
- Installed app: it is now called by the name of your installation (Settings, General) instead of always "FerrumNix".
- Files: uploads keep their progress display when you switch to another section. They always carried on in the background, but the display was gone and did not come back. Closing or reloading the window, or signing out, now asks first while files are still being uploaded.
- Photos: a library may now hold up to 1,000,000 photos and videos instead of 300,000.
- Photos: thumbnails are prepared two at a time on servers with four or more processor cores, which shortens the first run over a large library. Requests from the app still go first.
- Photos: large libraries answer faster. The list is put together only once when several requests need it, stays valid longer, and an older state is shown while the new one is being prepared.
- Files: the first scan of a large folder with many photos, videos or music is much faster, because these files are no longer opened one by one for text.
- Diagnostics: a first scan that takes hours on a large NAS is no longer reported as a hang.
- Calendar: subscribe to calendars from elsewhere, so their events show next to your own: by a calendar address (.ics or webcal, as Google, Outlook and iCloud offer it) or from a CalDAV account with sign-in. FerrumNix fetches them regularly, every hour unless you choose otherwise. Subscribed calendars are read-only, can be shared, appear on the overview and reach your phone with the others. Reminders from them are off at first. Address and password are stored encrypted. Addresses in the home network are open to administrators only.
- Calendar: events from Outlook with another time zone (invitations, imported files) were shown at the wrong time when Outlook used its own names for time zones.
- Calendar: importing an .ics file skips single unreadable entries instead of refusing the whole file.
- Calendar: a new account could start with two calendars of the same name.
- Phone: on devices with a gesture bar at the bottom, cover, title and buttons of the player bar sat too high, so that the progress line ran across them. The space for the gesture bar was counted twice; the same is fixed for the detail panels and the progress card of uploads.

## 0.9.18

- The icon of the installed app (phone and desktop) now follows your own logo, as do notifications. Any shape works; FerrumNix puts the logo on a square background that fits it. Android picks up the new icon by itself after a while, on the iPhone remove the app and add it to the home screen again.
- The account menu at the top right now lists every page of your account. Sign in with a passkey, Change password and the order of the navigation were missing there and could only be reached through the sidebar of the account area.
- Text recognition: new version of the tool behind it (OCRmyPDF 17 instead of 16), with many fixes for damaged, cropped and unusual PDFs. Documents that are already recognized stay as they are.
- Image: based on Alpine 3.25 with newer versions of the tools for backups, transfers, PDFs, mails as PDF, music and videos; the libraries of FerrumNix itself are up to date as well.
- Plugins: the Plugins page can now only be changed from the allowed networks; from outside you can view it, but not change the list of networks, pair plugins or set credentials. Before, an administrator account was enough to add any network from outside. A list that would lock you out is refused, every change goes into the log, and all administrators get a notification when the networks change. If nothing else helps, `ferrumnix reset-plugin-networks` on the server puts the list back to private networks.
- Notifications to other services: every account can send its notifications to ntfy, Telegram, Matrix, Discord, Gotify, by mail and many more, under Account, Notifications. Up to ten targets, each with a test message. The addresses are stored encrypted, and nobody else sees them.
- Choose what goes where: the same page lists every kind of notification that fits your sections and rights, with a column for the app and one for each target. Administrators also choose among backups, server and plugins. The bell still shows everything.
- New notifications: a sign-in to your account from a network not seen before; for administrators storage running low, a failed background job, a blocked sign-in after too many attempts, a new administrator and, off at first, every successful scheduled backup.
- Services in the home network are open to administrators only at first; a switch under Settings, Security allows them for all accounts.
- Folders, files and lists that FerrumNix creates by itself now carry a name in your language instead of always a German one: your inbox folder, the note of the overview, the folder for fetched mail, restored backups, the area of a deleted account, edited copies and exported pages, the first address book and calendar. Whatever exists keeps its name, and nothing is renamed when you change the language.
- Phone: the menu behind "More" shows the sections as a narrow column of icons on the left, with the folder tree or the sidebar of the page next to it over the full height. Before, the large buttons left room for only a few folders. Pages without a sidebar, such as the overview, keep the large buttons with names.
- Fetched mail still finds your inbox after you rename its folder, and the inbox takes on the new name in the sidebar. Before, mailboxes without a chosen inbox stopped with an error.
- Invitations and the birthday calendar for other devices are in English for accounts that use neither German nor English. Before, they were in German.

FerrumTix (the plugin for servers, now 0.2.2):

- Image based on Alpine 3.25, updated library for SSH connections. Nothing changes in how it works.
- Alert for drives that run too hot: at or above a limit for a while (55 °C for hard disks and SATA SSDs, 70 °C for NVMe, after 30 minutes), with your own limit for every single drive. The temperature is read every 15 minutes without waking sleeping disks.
- New notification when updates are available, new security updates appear, or Synology offers a new version of DSM. Servers that install their updates by themselves stay quiet.
- Every kind of notification can be chosen on its own for the app and for each service, 22 in all.

## 0.9.17

- Sign in with a passkey: fingerprint, face or the PIN of your device instead of username, password and code. Set it up for each device under Account, Sign in with a passkey; this asks for your password and, if you have one, the code of your second factor. Password and code keep working. Needs HTTPS and a host name. The password vault stays separate and locked.
- Setting a password for an account, resetting its second factor, and "Sign out on all other devices" when changing your own password also remove the passkeys for signing in.
- Sign-in page: password managers on the phone recognize the fields for username, password and code more reliably, also when they fill them in silently. The same goes for setting up, changing the password and unlocking the vault.
- Codes of the second factor and recovery codes can be pasted the way apps copy them: with non-breaking spaces, other hyphens, a name in front, or the whole list of recovery codes (the first one is used). Before, a correct code was rejected because of such characters.
- Password vault: its passkey now carries "(Passwords)" behind the username, so you can tell it apart from the one for signing in.
- Plugins: when a plugin has been updated while its page is open, a notice asks you to reload; before, the old page kept running and could show nonsense.
- Diagnostic log: the result of every action a plugin carries out (kind, success or error code, duration), without names or paths.
- Plugins: a download from a plugin may take as long as it needs. Before, it was cut off after the time limit of the plugin (2 minutes for FerrumTix).

FerrumTix (the plugin for servers, now 0.2.1-9):

- Synology: download single files and folders straight from a snapshot. One file comes as it is, a folder or several files as a ZIP; nothing new is created on the NAS. Large downloads need this version of FerrumNix as well.
- Automatic updates of FerrumNix wait for a running backup. Before, the question went to a wrong address and always counted as "nothing is running".
- New button "Shut down" for a server. You type its name to confirm, and the question warns if FerrumNix runs on that server or if guests go down with it. A server you shut down here is not reported as an outage.
- Terminal: after coming back to a session, no more stray characters such as "1;2c" at the prompt that nobody typed.
- Terminal: the last line is no longer cut off at the bottom.
- Terminal: the name of the server stands in large letters above it, in a colour of its own, with a warning on the server FerrumNix runs on.
- Overview of a server: "Edit" and "Remove" are at the bottom right, away from the buttons you use every day.
- Buttons next to each other at the end of a form have the same height.
- Overview of a server: the bars of the disks start at the same place as those for processor and memory, and long names of disks are no longer cut off so early.

## 0.9.16

- Help: plugins have their own chapter in the manual, with installing, updating, backing up and troubleshooting FerrumTix. F1 on the Plugins page opens it.
- Overview: tiles of plugins are measured every 30 seconds while the overview is open and visible (if the plugin supports it), and show fresh values as soon as you open the overview; otherwise every minute as before.
- Red state dots (overview, backup, transfers, plugins) sit in line with their text; before, they were a few pixels too high.
- Plugins can ask whether FerrumNix is busy with a backup before they restart it. FerrumTix uses this when it updates FerrumNix automatically.

FerrumTix (the plugin for servers, with its own version number, now 0.2.1):

- The plugin for servers is now called FerrumTix, with a new image name.
- Docker: containers are watched, with a notification when one stops, becomes unhealthy or keeps restarting; processor and memory use per container; details of a container; volumes with their size.
- Docker: create compose projects, take over existing ones and remove them. Projects can update themselves in a time window, including the project that runs FerrumNix and FerrumTix.
- Synology: shared folders with volume, limit and snapshots; take snapshots, delete any that are not locked or needed for replication, also several at once.
- Synology: browse a snapshot and bring back single files and folders into a new folder of the shared folder. Nothing is overwritten.
- Synology: replication plans of Snapshot Replication with their last and next transfer; "Transfer now" takes a snapshot and sends it to the other NAS right away.
- Synology: add, change and delete rules of the reverse proxy, with websockets at a click.
- Services: the output of systemctl status and an excerpt of the log for every service; failed ones come first and open straight from the overview and the notification.
- The parts of an area (Docker, Synology, Proxmox, hardware, services) are tabs in a second row instead of one long page.
- Servers are measured every 30 seconds while you are looking at them, otherwise every minute.

## 0.9.15

- Files and documents: a saved mail (.eml) opens like in Mail, with sender, recipients, text and attachments, even if no mailbox is set up. Attachments can be opened, downloaded and saved to Files; pictures from the internet stay blocked until you ask for them.
- Plugins: administrators can pair plugins under Settings, Plugins. A plugin is a separate program in its own container next to FerrumNix; it can bring its own pages, tiles for the overview, notifications and jobs. Pairing shows the rights a plugin asks for and needs a code from the plugin log; a new version that asks for more rights waits for approval. Credentials of a plugin are stored encrypted and only that plugin can read them. Plugins limited to the home network can only be used from the allowed networks (for example the home network or your VPN). Every change made through a plugin is logged. Without plugins nothing changes.
- Plugins can bring one overview tile per device, for example one for each server with its load, memory and disks. Every tile can be shown, hidden and arranged on its own under Customize.
- Plugins can keep a connection open for as long as you use it, for example for a terminal. It ends when you sign out, when the session is ended elsewhere and when the plugin is switched off, and the diagnostics no longer take it for a request that hangs.
- Diagnostic log: names of servers and containers in the addresses of plugin pages are replaced and no longer end up in the log.

## 0.9.14

- Photos: share a photo or a whole selection (also from different folders) with one link, from the selection bar or below the picture in the large view; the link shows the photos as a small gallery with optional ZIP download. "Send" hands the photo files to another app through the share menu of the device (where the browser supports it).
- Photos: the filters "Only favourites", minimum rating and colour label from the filter menu, and "Clear filters", now update the gallery; before, only the address changed.
- Language: chosen on its own page in the account area; the account menu shows a single entry with the current language instead of the whole list.
- Administrators: Backup has its own entry in the rail, right above Settings, and opens the backup overview; the side bar of Settings no longer lists the backup pages.
- Viewer: pictures use the whole area on a black background; the bars and arrows lie on top and fade out when the mouse rests, moving it (or a tap on the phone) brings them back. New "Full screen" button for pictures.
- Viewer: flipping through photos is much faster. Large JPEG photos are shown in a screen-sized version (made once on the server and kept) instead of the full original of several MB, the thumbnail appears at once while it loads, and the next and previous pictures load ahead. The original is fetched only when you zoom in further.
- Viewer: zoom pictures with the mouse wheel (around the pointer) or two fingers, drag to move a zoomed picture, double-click to switch between fitted and 2.5 times, + and - zoom around the centre.
- When a new FerrumNix version or build is running on the server, open pages show a notice with "Reload" (checked with every request, when returning to the window and every 5 minutes). The status bar and "About FerrumNix" show version and build, for example 0.9.13-2.

## 0.9.13

- Documents: an .eml file in an inbox that cannot be converted is remembered across restarts; before, every restart tried each such file again until the conversion timed out (3 minutes each), and new documents waited meanwhile.
- Documents: a picture that text recognition cannot read (for example a CMYK JPEG or an HEIC photo saved as .jpg) is converted first and recognized again instead of failing.
- Documents: the details panel and the inbox card of a duplicate show where the existing document is stored (area, folder and file).
- Documents: "Compare" on a duplicate (inbox card, context menu, details panel) shows the new and the existing document large side by side with their details, and either one can be deleted from there.
- Documents: after deleting one of the two in "Compare", the view moves on to the next duplicate and only closes when none is left.
- Documents: new setting "Pictures in the inbox". With "Recognize on request or when filing" a photo or scan in an inbox stays a picture, so it can be cropped and rotated first; "Recognize text" on the inbox card, in the details panel or the selection bar turns it into a searchable PDF, and filing does the same at the new place. The default stays as before: pictures are recognized right away.
- The back button or gesture (phone and browser) now closes the topmost open view instead of leaving the page: the viewer (also in Photos), dialogs, editors, the book reader, the full player, the duplicate comparison and context menus. Opening Files no longer leaves an extra entry, so back from Files goes to the previous page.

## 0.9.12

- Photos: as soon as photo folders are chosen, the server makes the thumbnails in the background, newest photos first, so the Photos view does not have to be open; tiles you are looking at still come first.
- Photos: thumbnails load in order, the tiles you can see first, then those below and above, at most four at a time; tiles outside the view no longer hold up the visible ones.
- Photos: opening a picture no longer stays black while thumbnails are still being made; the grid pauses new thumbnails while the large view is open. Thumbnails that were started are finished and kept even when you leave the page, and thumbnails of large JPEG photos are made several times faster.
- New section Photos: all photos and videos from the photo folders you choose, as a timeline by day, month or year with a year strip on the right for quick jumps, or grouped by camera, file type or folder (with a folder tree). The date comes from the EXIF data of JPEG, HEIC, AVIF, PNG, WebP, TIFF and camera RAW files, otherwise from the file name, otherwise from the last change. RAW and JPEG with the same name show as one entry. Sidecar files such as XMP never appear here (Files still shows them).
- Photos: favourites, stars, colour labels and keywords are your own and stay in FerrumNix; files are never changed and no sidecar files are written. Set them from the heart on a tile, from the selection bar (long press on phones, Ctrl and Shift with the mouse, a whole day with its circle), with the keys 0 to 5, F and Alt+1 to 9, or below the picture in the full view.
- Photos: search over names, folders, cameras, lenses and keywords; filters for date range, kind, rating, colour label, camera, file type and folder; sorting by date taken, name, size, stars or camera; downloading a selection as one ZIP file across folders. Administrators can assign photo folders like music and book folders.
- Documents: create a rule from a document. On the inbox card and in the details panel, "Rule from this document" opens the rule form filled in with what is set on the document (correspondent, document type, tags, storage path) and with conditions from the file name and the mail sender; the rule starts switched off until you have checked it. If a rule made the suggestion, "Edit matching rule" opens that rule.
- Documents: on the inbox card the date field lines up with the correspondent field next to it (same height and text size).

## 0.9.11

- Documents: the date field can be typed in again. In the details panel the cursor no longer jumps out after the day or month, the year takes all four digits, and half typed dates are not saved; the same field is used on inbox cards, in bulk editing and for the date range filter.
- Files and documents: thumbnails for Word, Excel and PowerPoint files (also the old .doc, .xls and .ppt), OpenDocument, RTF and text files show the real first page, drawn on the server by the office core. Linked pictures from the internet are never loaded.
- Documents: edit PDF pages and pictures right in the documents view (details panel, viewer, context menu and inbox card). The Edit permission on the document is enough; replacing the file keeps all details of the document.
- Documents: changing more than 500 selected documents at once (filing, tags, correspondent and the other bulk actions) no longer fails with "Something went wrong"; the same for book categories.
- Documents: drag documents (or the selection) from the table or tiles onto a correspondent or document type in the side bar to assign it, or onto a tag to add it.
- Trash: the page now shows the trash of all areas together (choose one area in the bar). Deleted documents stay in the trash of the area they came from and were not visible from your own files before.
- Documents: an inbox with more than 200 documents loads the rest ("load more"), the message after a bulk change disappears when the list reloads, and in the correspondent and tag fields Enter takes the highlighted entry (arrow keys reach "create").
- Phone layout: drop-down fields and form columns no longer grow wider than the screen when a correspondent, document type or other entry has a long name (document filters, inbox cards and all other forms).

## 0.9.10

- Image: based on Alpine 3.23 with a newer text recognition that no longer fails on some PDFs ("pikepdf.Object is not a Dictionary or Stream") and reads PDFs with an owner password directly.
- Documents: text recognition copes with more difficult files. With PDF files left unchanged, digitally signed PDFs are recognised too (the file stays signed). A PDF with a damaged structure or with an owner password only is repaired or unlocked into a temporary copy and recognised from there, the original stays as it is. If recognition still fails but the PDF already has a text layer, that text is used and the document no longer counts as "Without text". PNG pictures with transparency are put on a white background first instead of failing.
- Documents: every 15 minutes the inbox run also removes filed documents whose file was deleted outside FerrumNix; they showed up as "Without text" and could not be opened.
- Documents: inbox documents whose file no longer exists (deleted or moved outside FerrumNix) are removed by the next inbox run instead of failing text recognition again and again, even if their inbox is gone; filed documents without a file stop waiting for text recognition. Nothing is removed while an area is empty, for example an unmounted share.
- Documents: when the server may not write in an inbox folder (for example a NAS share with other permissions), text recognition now reads the text of pictures without turning them into a PDF next to them, so search, rules and date still work. Such failures show "access denied" with the cause instead of a bare failure, and the log names the cause (without the path).
- Documents: the document date now comes first from the text (also with month names such as "30 November 2026"), then from the file name. A year folder in an inbox safeguards it: only dates in that year count, otherwise January 1 of that year; a date of birth or an old contract date in the text no longer becomes the document date.

## 0.9.9

- Documents: a date in the file name now wins over a date found in the text. A new inbox document gets its title from the file name and a date from the file name right away, and in an inbox subfolder structure (correspondent/year) also the correspondent and year, before text recognition runs. The values show in the details panel at once and stay until you change them; the date from the text and rule suggestions follow later.
- Documents: inboxes can be filtered by correspondent, document type, tags and search term.
- Documents: the document list and inboxes load 200 documents at a time instead of 50.
- Documents: a document recognised as a duplicate can no longer be filed (single or in bulk) while the existing document is still there; it can only be deleted.
- Documents: after assigning tags, correspondent, type, date or storage path to several documents, the selection stays.
- Documents: with PDF files left unchanged, text recognition no longer needs write access in the folder (its temporary file goes to the data folder), so it also works on NAS shares the server cannot write to. At most 20 .eml files are converted per inbox run, so other documents no longer wait behind a large batch of mails.

## 0.9.8

- Documents: .eml files in an inbox become a PDF with header plus the attachments as separate files, like fetched mail, in the folder of the .eml; the sender counts for rules and sender addresses. The .eml goes to the trash afterwards.
- Documents: text recognition no longer changes PDF files. By default the recognized text is stored only in the database and used for search, rules and date; the file stays the original. The new setting PDF and text recognition (Settings, Documents) switches back to writing a text layer into the PDF. Pictures still become a searchable PDF.
- Documents: correspondents have sender addresses (an address like invoice@utility.com or a domain like *@utility.com). Fetched mail gets the matching correspondent in the inbox automatically; an exact address wins over a domain, and rules always come first.
- Documents: a new inbox document gets title, correspondent, date and document type set right away from the suggestion, so they show up in the details panel and the table too, not only on the inbox card. Values you change stay; reprocessing only updates values that still match the old suggestion.
- Documents: rules now win over the correspondent taken from an inbox subfolder.

## 0.9.7

- Documents: inbox rules can be duplicated (button in the row and context menu). The copy is named "Name (copy)", starts switched off and opens for editing right away (issue 13).
- Documents: every inbox card now has Delete, which moves the file to the trash; before, only duplicates could be deleted there (issue 14).
- Documents: an inbox card whose file was deleted or moved outside FerrumNix no longer gets stuck. Delete removes it even without the file, and the next inbox run clears such cards by itself. Errors on the inbox card now say what went wrong instead of "Something went wrong", and a file restored from the trash into an inbox is picked up right away (issue 15).
- Documents: a document lying directly in an inbox folder now always shows up in that inbox. Before, a document that had been filed and was then moved back into an inbox by hand kept its filed state and could not be filed again.
- Documents: files in subfolders of an inbox become documents as well, at any depth. An archive already sorted by correspondent and year (Inbox/Utility/2021/Invoice.pdf) gets the correspondent suggested from the first folder (created if it does not exist yet) and the year from the year folder: a date found in the text stays if it lies in that year, otherwise January 1. Empty folders stay after filing.

## 0.9.6

- Calendar: invitations can include a share link to the linked document (Include a share link to the document). Attendees can view and download it without an account; the link lasts until 30 days after the event, shows up under My shares and is reused when the event changes. Cancellations do not carry it.
- New > New diagram now really suggests a .drawio name; the name in the dialog still ended in .drawio.svg.
- Files: the details panel no longer shows the document fields for ordinary photos, videos and audio files. A button Treat as document brings them up when you want to file such a picture; files that already are documents show them as before. Create event only appears together with the document fields; its label is shorter now, so the button no longer wraps (issue 11).
- E-books: opening a book again offers Continue reading at the saved place again, and the saved place is no longer overwritten with the start of the book when the reader applies your account settings (issue 7).
- E-books: in the Sepia and Dark colors, books that set their own text color (often black) or white boxes are now readable; pictures stay unchanged (issue 8).

## 0.9.5

- Context menus everywhere: right click, or a long press on phones, now works on almost every entry in a list, with the same commands as its buttons, the selection bar and the detail panel. New are documents, inbox cards, books, backup plans, repositories, archives and SSH keys, transfer targets and connections, accounts, groups, areas, jobs, trash, shares, versions, archive contents, tags, correspondents, rules, storage paths, saved views, mailboxes, mail attachments, contacts, address books, calendars, tasks, vault groups and attachments, passkeys, app passwords, offline entries, notifications, playlists, artists, Lyrion albums and tracks, conversions, music and book folders and book highlights. Mail, folders, wiki pages and vault entries now also open their menu with a long press. Escape closes only the menu, not the dialog behind it.
- .drawio files show a diagram symbol in tiles and lists instead of the plain file symbol.
- F2 renames the selected file or folder in the normal file view too, not only with two panes.
- New > New diagram now creates a .drawio file that opens straight in the diagram editor with a double click. Type .drawio.svg or .drawio.png into the name to get a picture with the diagram inside instead.
- Repositories, archives, SSH keys, transfer targets, connections, jobs, diagnostic files and library folders show the accent frame when the pointer is over them, and keep it while their context menu is open.
- Mail: system folders (Sent, Drafts, Archive, Spam, Trash) no longer offer Rename and Delete in their context menu, and the server refuses both.
- Calendar: the birthday symbol in the side bar now lines up with the settings symbols above it.

## 0.9.4

- Diagrams: draw a flowchart, org chart, network plan or UML diagram right in the browser with the diagram editor draw.io. New > New diagram creates one and opens it. Diagrams are saved as .drawio.svg, a picture the files show with a thumbnail and wiki pages can embed, which still holds the whole diagram; .drawio.png and .drawio files open as well. Saving keeps versions and asks before overwriting someone else's changes, like office files. The editor runs sealed off and loads nothing from the internet, and it also works on phones and tablets.
- Document date: the date right after a label such as Invoice date, Rechnungsdatum or Date now wins over other dates in the text, in all interface languages. Your own labels can be added under Settings > Documents. More formats are recognized (31-12-2026, 31/12/2026 and month names in all interface languages); for dates like 03/04/2026 an unambiguous date in the same document decides, otherwise the account language.
- New > New presentation opens its name dialog again.

## 0.9.3

- E-books on the iPhone: EPUB books now show their text in Safari and every other browser on iOS, and the progress bar moves as you read. Before, the pages stayed blank there while the table of contents worked.
- The reader remembers its look for your account: colors, font, font size, line spacing, margins and page turning or scrolling now apply to every book on every device. Settings this browser already knew are taken over the first time.
- More languages: the interface is now also available in Dutch, French, Spanish, Italian, Portuguese, Polish, Danish and Swedish. Only the language in use is loaded. Texts a language does not have yet appear in English. The Docker image now includes text recognition for all these languages; turn them on under Settings > Documents and text recognition. The handbook stays in German and English.

## 0.9.2

- More thumbnails: tiles and the viewer now also show JPEG XL, JPEG 2000, Photoshop (PSD, the stored composite image), OpenRaster and Krita (ORA, KRA), OpenEXR, Radiance HDR and PFM (bright areas are toned down softly instead of cut off), TGA, QOI, DDS, PCX, SGI, Sun Raster, XBM, XPM, Netpbm (PPM, PGM, PBM, PNM, PAM) and WBMP, as well as the JPEG variants JFIF, JPE and JPS and animated PNG (APNG, first frame). The viewer shows the formats browsers cannot display through the large preview.
- More camera RAW formats: SRF, ARQ, FFF, MEF, MOS, DCR, CAP, RAW, Canon CRW and Sigma X3F, with the picture the camera stores in the file. The search for that picture now also looks at the end of large files.

## 0.9.1

- Music bar always visible: under Account > Appearance the new switch "Always show the music bar" keeps the music bar (or the mini player) at the bottom of every page, as on the music page, on the computer and on the phone. Off by default: outside the music page the bar then shows only while music plays and for 15 minutes afterwards, as before. The setting belongs to the account and applies to all its devices; without the Music section it is not offered.

Security (audit of 0.9.0):
- Passwords: your browser now remembers the key fingerprint of everyone you share with (stored encrypted in your vault). Keys are only handed out automatically to recipients whose key still matches. New recipients, for example new members of a shared account group, and recipients whose key changed now wait for your confirmation with name and fingerprint ("Confirm recipients" in the sidebar, a note above the list and in the share dialog); a changed key comes with a clear warning. Existing recipients are taken over once, silently. When an administrator resets a vault, shares that went directly to that account now end as well.
- App passwords are now revoked when an administrator sets the password of an account, when the second factor is reset (also with `reset-2fa` and `reset-access`) and when you change your own password with "Sign out on all other devices". Creating an app password and turning on the second factor now ask for your password.
- Calendar: an account with write access to a shared calendar can no longer make FerrumNix send invitations or cancellations through someone else's mailbox. Invitations only go out when the mailbox belongs to the acting account and the organizer is its address. At most 10 reminders per event count; accepting an invitation drops the reminders of the foreign organizer.
- Mail: when replying, forwarding or opening a draft, embedded images are inserted per image and only with safe Content-IDs; quoted HTML gets the same cleaning as the reading view.
- Watch: pages in the home network can only be watched by administrators (with the setting on).
- Lyrion: redirects only go to the configured server, and only audio is played, cached or mirrored.
- Backup: user and host of ssh repositories are checked strictly, also before every run; in "one repository per folder" folders with "::" in the name fail with a clear message.
- Outgoing connections recognise NAT64 and 6to4 addresses; Web Push uses the same check. FFmpeg only opens files and pipes.
- Markdown (wiki, viewer, published pages): raw form elements are removed (task list checkboxes stay), style attributes keep colours, fonts, borders, spacing and sizes but no positioning or images.
- Links in notifications only lead to pages inside FerrumNix. The e-book reader never shows a broken page uncleaned.
- Fix (offline reading): a response arriving right after signing out or switching accounts could store data of the previous account on the device again.
- Fix: while the music library was being read, the database could stall for several minutes on a busy disk; saving the player state then took up to a minute. Large sorts now stay in memory instead of a temporary file on disk, and reading the music library no longer asks the database to sort at all.
- Sharing a document requires the Documents section.

## 0.9.0

- Fix: sort orders are now remembered per account and apply on every device, also after reloading or switching sections. This covers Music (albums and the track table), Lyrion, Books, Bookmarks (also list or grid), Watch, the Documents table and inboxes (sort as well as table or tiles), the pages for correspondents, tags, document types, storage paths and rules, the server half of the two-pane view and the comparison of two backup archives. Bookmarks and Watch take over the order this browser remembered so far. Categories with a fixed order, such as "Recently added" or "Most played", keep it. Tile sizes stay remembered per browser as before.

- Number on the app icon: the installed app now shows how many mails in the inbox of all your mailboxes are unread, the same number as "Mail: n unread" in the status bar. It updates while the app is open and, while it is closed, with every notification on the device. It shows on iPhone and iPad in the app added to the home screen with notifications allowed, and on Windows, macOS and ChromeOS when the app is installed; Android usually shows only a dot, Linux nothing. Switch it off under Account > Notifications ("Show unread mails on the icon of the installed app", on by default, applies to all devices of the account). Without the Mail section there is no number; signing out removes it.
- Fix (Mail): opening mails, loading mails in advance and "Available offline" no longer fail in bursts with "busy" when more requests come in than a mailbox has connections (two). A request now waits up to 15 seconds for a free connection, in the order it arrived; opening a mail still goes before loading in advance. Only after that the server answers "busy".
- Fix (Mail): loading in advance stops at the first "busy" answer instead of asking for the next mails at once.
- Fix (offline reading): mail folders download at most two mails of a mailbox at a time and try a mail again a few times with growing pauses when the server is busy, instead of skipping it until the next run. Unticking the folder still stops at once.
- Fix (Lyrion): albums and tracks without artwork no longer request a cover that does not exist; they show the placeholder right away. The lock screen and media keys get no empty picture for such tracks.

## 0.8.9

- The logo at the top left now opens the first visible menu entry after the overview, in your own order.
- Navigation: the overview now always stays at the top of the main menu and can no longer be moved; it can still be hidden, then the next entry is on top. "Settings" for administrators stays fixed at the bottom; no entry can be dragged below it. Saved orders with the overview elsewhere stay valid and are corrected.

- Navigation per account: under Account, the new page "Navigation" lets everyone choose the order of the main menu and hide entries they do not use. Drag an entry by its handle (mouse or finger) or use the up and down buttons; "Reset to default" brings back the standard menu. Changes apply at once and follow you to every device. Only the sections an administrator enabled for the account are listed; hidden sections stay usable through search, links and the overview, they just leave the menu (with their numbers). At least one entry stays visible, "Settings" for administrators always stays last.
- On a phone the bottom bar shows the first four visible entries in your order, "More" lists all visible ones.
- If you hide My files, the app starts at your first visible entry; the logo leads there too.
- A right click on an entry of the menu on the left offers "Hide" and "Customize navigation ...".

## 0.8.8

- Fix (Watch): the red dot at "Watch" in the navigation no longer stays forever after a watch failed. It now shows only for failures that started since your last visit to Watch and disappears when you open it, like the numbers at the other sections. Paused watches never count, neither for the dot nor for the error count on the overview. The failure stays visible at the watch itself.
- The navigation now asks Watch only for its numbers instead of also loading the latest events every minute.
- Fix (offline reading): ticking a mail folder under "Available offline" in the mailbox settings no longer locks the list until all its mails are downloaded. The choice applies at once and the folders stay clickable; next to the folder you see a spinner with "Loading ... 37 of 200" (other chosen folders show "Waiting ..."), afterwards the space it takes. Unticking a folder while it loads stops the download and removes what was already stored. Progress also shows in the header as before.
- Books: a details panel on the right like in My files and Documents (width adjustable, shown or hidden with the info button, remembered per browser; on narrow screens a sheet from below while a book is selected). It shows cover, title, authors, series and volume, language, format, size, location (a click opens the folder), modified date, your reading progress with last read and the number of your bookmarks and highlights, your categories, and the buttons Read, Download, Available offline and Delete.
- Books work like My files now: a click selects (Ctrl adds, Shift selects a range, arrow keys move the selection), a double click or Enter opens the book, and a round "Read" button on the cover (on hover, like the play button of albums) opens it directly. On touch devices a tap still opens a book while nothing is selected. Several books can be selected; the bar at the top offers Categories and Delete for all of them.
- Book categories: each account sorts its books into its own categories (private, like the reading progress; a book can be in several). They appear in the sidebar of Books above the authors with the number of books, including "No category"; a click filters (the address keeps the filter, so Back works). Create with "+", rename or delete with a right click or a long press, change the order by dragging. Deleting a category keeps the books. Categories follow a book when it is moved or renamed, rest in the trash with it and come back when it is restored.
- Deleting a book moves it to the trash, only with write permission on its folder and after a question that names the book.
- Offline reading in general: a download no longer greys out the offline buttons of everything else. Books, albums and the "Available offline" page only lock the entry that is loading, removing an entry stops its download, and the app takes a short break every few files so it stays responsive during long downloads.
- Music: the artist name is now a link to the albums of that artist wherever it appears: in the full player under the cover, the player bar, the mini player, the queue, album tiles (also random albums and the Discover categories), the album header, the track table and the track lists of albums and playlists. For a track the link goes to the artist of the track (on a compilation the one who sings), for an album to the album artist. On a Lyrion server the link stays on that server and filters its library by the artist; if the server has no artist of that name with albums of their own, a short note says so. Opening a link closes the full player and folds the mini player into the bar. The album name in the player bar and the album column of the track table now also lead to the album. Ctrl or middle click opens the page in a new tab.

## 0.8.7

- Emergency access: new server command `ferrumnix reset-2fa <username>` resets only the second factor of an account (authenticator app and recovery codes) and ends its sessions. Unlike `reset-access` the password stays, so the password vault keeps opening with it, and app passwords keep working. After signing in, set up the authenticator app again.
- Fix (accounts): resetting your own second factor, or setting your own password, in the account management no longer ends in "Something went wrong". Both end all sessions of the account, including the current one; the app now says so before (with "Reset and sign out" or "Set and sign out") and afterwards goes straight to the sign-in page with a short note instead of reloading the lists.
- When your session ends while the app is open (expired, signed out on another device, ended by an administrator), the next action now leads to the sign-in page with the note "Your session has ended" instead of an error message.
- Sign-in: the field for the code from the authenticator app no longer cuts off a recovery code typed or pasted into it (it held only 7 characters); the server already accepted recovery codes there.

## 0.8.6

- Markdown editor and wiki: the picture button now offers "From this device" (as before) and "From your files". The second opens a picker in the folder of the page that shows only pictures, also from other folders and areas. A picture in the folder of the page or below is just linked; one from anywhere else is copied to "assets" next to the page (a taken name becomes "Name (2)") and the link points to the copy, so wikis and published pages show it. The alt text is the file name without extension.

- Keyboard: Page Up and Page Down now move the selection by one page (as many rows as are visible, in tile views as many rows of tiles, staying in the same column), and Home and End jump to the first and last entry, instead of only scrolling the list. In Mail the mail opens like with the arrow keys; with Shift the selection grows like Shift+arrow, and End loads the next page of a longer folder. In the reading pane the keys still scroll the mail. The same now applies to files (grid and list, also both halves of the two-pane view, which used to jump a fixed 15 rows), documents (table and tiles), contacts, bookmarks, watch, books, music, the password manager, backup, the trash and every other list with arrow key navigation. Ctrl+Page Up/Down stay with the browser.
- Fix (Markdown editor): inserting a link no longer freezes the editor. After the link button the cursor stood between the brackets and nothing could be typed any more; bold, italic, strikethrough, code (buttons and Ctrl+B, Ctrl+I) had the same fault. Without a selection the link button now puts the cursor between the square brackets for the text; with a selection that becomes the link text and the "https://" placeholder of the address is selected, so typing replaces it. New: Ctrl+K inserts a link. Page suggestions in the wiki also work inside a link made with the button and replace its placeholder address instead of adding a second one.

## 0.8.5

- Mail on the phone: more room for the mail itself. The note about blocked images from the web is now one slim line ("8 images blocked" with small "Show" and "Always" buttons, the full sentence as tooltip) instead of a box of up to 164 px. Linked events show as one line, attachments as one row that scrolls sideways, "Add to contacts" and "Save all attachments to files" as icons with tooltip, and the invitation card is a little tighter. In a mail with linked event, blocked images and two attachments the content now starts at 266 px instead of 550 px from the top. The note uses proper singular and plural ("1 image", "8 images") in German and English, also on the computer.

## 0.8.4

- Fix (music): album covers on the Artists page (and every other view) show up right away instead of after a long wait. Covers from a picture in the album folder (cover.jpg, folder.jpg and similar) are now prepared in the background like covers embedded in the music files, in the three sizes the tiles and bars use; before, each one was only made when a tile first asked for it, at most two at a time and with the whole picture read over the network drive, so albums never shown before (such as the newest album of each artist) stayed empty for a long time. Covers embedded in music files are now also prepared in the size used on high resolution screens. When several tiles, the player bar or several requests ask for the same cover at once, it is made only once. Covers no longer wait for the library to be rebuilt every two minutes: a burst of tiles after that time used to rebuild the whole library once per tile.
- Fix: daily tasks (database copy, emptying the trash, cleaning up thumbnails and the music cache, and the other tasks with long intervals) now also run when the server restarts more often than once a day. Before, each task waited its full interval after every start. Now each task continues from its last successful run (a task that is overdue runs a minute or two after the start, staggered so they do not all start at once).
- Fix: when the database is briefly busy, the app no longer treats you as signed out. A failed session lookup now answers "temporarily unavailable" instead of "not signed in", so the offline copies on the device are kept; a cancelled request is no longer logged as an error.
- Music: reporting a play no longer rebuilds the music library (on large collections up to two seconds per play); the library stays in memory longer and is refreshed when music files are added, removed or moved.
- Privacy: the diagnosis log no longer contains user names and IP addresses at sign-in (only the account number), file and folder names in error messages, names of backup archives, keys of the birthday calendar subscription and other variable parts of addresses. Errors are logged by their kind (for example "mkdirat: permission denied"); cancelled requests are not logged as errors.
- Diagnosis: a failed preload of a backup archive list names the Borg message (for example LockTimeout). Health checks and task runs without a result ("0 documents processed") no longer fill the log. The start message shows the full path of the data folder.
- Thumbnails that cannot be made are no longer asked for again on every folder view (the answer is kept for an hour). The notification bell only checks for news while the page is visible, and the document inboxes are refreshed once a minute instead of once per sidebar.
- Mail: large mails open at once. Until now a mail was loaded completely, with all attachments, before anything appeared; over a slow line a mail with a 10 MB attachment took about 8 seconds and a mail over 25 MB could not be read at all. Now only the text, embedded pictures and invitations are loaded; attachments come only when they are opened, downloaded or saved to the files (measured with 100 ms per round trip and 2 MB/s: 10 MB attachment 7.5 s before, 0.25 s now; 20 MB attachment now readable in 0.3 s). Small mails need one round trip to the mail server instead of three, marking as read included.
- Mail: while a mail loads, the reading pane already shows its sender, subject and date from the list. The folder list and the message list load at the same time when the page opens.
- Mail: the folder list, moving to the trash and searching in all folders no longer ask the mail server once per folder; with servers without LIST-STATUS and 24 folders this took 2.5 seconds, now 0.2 seconds.
- Mail: checking a folder for changes (when the list opens and after a report of new mail) only asks for what changed instead of the flags of the newest 5000 mails (about 100 KB less per check with 3000 mails). Mails deleted on another device and flags of older mails are taken over by a full check at least every five minutes.
- Fix (mail): after an interrupted connection to the mail server (router, server closing idle connections) a mail or the folder list no longer fails with "unexpected EOF" or "use of closed network connection". Connections unused for more than a minute are checked before use, and reading requests are repeated once with a new connection.
- Diagnosis: with the diagnosis log on, each mail request writes one line with the mailbox number and the time spent waiting for a connection, connecting, selecting the folder and fetching, plus the bytes transferred (level debug; requests over one second also at level info). Errors of the mail client are logged as kind (timeout, connection, server code) without the error text, which could contain addresses or folder names; cancelled requests are no longer logged.

## 0.8.3

- Security: a session now remembers whether its sign-in was confirmed with the second factor. Setting up the authenticator app keeps only the session it was set up in and ends all other sessions of the account; resetting the second factor ends all sessions of the account. Sessions that were not confirmed with the second factor no longer count for accounts that have one. After the update, accounts with a second factor sign in once more.
- Security: failed sign-in attempts are now also counted per account across all senders, and a successful sign-in only clears its own attempt instead of all failures of the sender. This applies to signing in, codes and recovery codes, changing the password, new recovery codes, unlocking the password vault (code and passkey), CardDAV/CalDAV and the bookmark sync. Locks still end on their own after 15 minutes.
- Security: setting up the second factor in several windows or on several devices at once can no longer activate a secret other than the one whose code was confirmed. Each setup belongs to the session that started it; if it was restarted elsewhere in the meantime, confirming shows a notice with "Start again" instead of activating anything.
- Security: changing the password, setting up the password vault, wrapping the vault again with the current password and renewing the vault recovery key now only take effect if nothing changed in another session since the request was checked; otherwise the page asks to reload. A recovery key that was just shown can no longer be replaced silently by a renewal from another window.
- Security: listing, viewing and extracting TAR.GZ archives now limits the whole unpacked data, including entries that are skipped or not selected, and stops when the request is cancelled or takes too long.
- Fix (music): the lists of the music page scroll to the end. Before, only the first 200 albums came, so with a large library sorted by name the list ended in the middle of A. Albums in every category and sort order (also Discover, the albums of an artist, search hits and the Lyrion view) and the track table now load the next page by themselves shortly before the end, until everything is there; artists are shown step by step. Pages never overlap or skip an album, also when the library is read again in between, and switching category, sort order or search drops pages still on their way. Tiles and rows outside the window are not drawn, so scrolling stays smooth with 10,000 albums.
- Music: search hits for albums are sorted by artist, then year (oldest first, albums without year at the end of the artist), then title, also in the Lyrion view; a sort order chosen in the Sort menu still wins. Sorting by artist in general now puts albums without year at the end of each artist.
- Documents, mail and bookmarks: the next page also loads by itself when scrolling near the end of the list (the button stays). Bookmarks no longer stop loading when the end of a short page stays in view.

## 0.8.2

- Fix (mail): the message list no longer hangs for half a minute while mails are loaded in the background. Loading ahead (next and previous mail, new unread mails, in the browser and on the server) now only uses a free connection to the mail server and always leaves one for the list and for opening a mail; mails over 5 MB are no longer loaded ahead. Several requests for the same folder at once (list, overview tile, a report of new mail) share one check with the mail server instead of queueing one after the other. If that check takes longer than two seconds, the list shows the stored state right away and updates itself as soon as the check is done.

## 0.8.1

- Mail: new messages arrive right away instead of at the next check. FerrumNix keeps a connection open to each mailbox (IMAP IDLE): mail fetched into an inbox is picked up a few seconds after it arrives, and the mail client, the unread counts and the overview tile update within about 15 seconds while the app is in use. Servers without IDLE keep the interval as before. New setting "Report new mail immediately" (on by default) under Documents and text recognition.
- Backup: a stale Borg lock left behind by an interrupted run (for example after restarting the container) no longer makes the next backup fail with "Failed to create/acquire the lock ... (timeout)"; FerrumNix breaks the lock and retries once. The same applies to loading the archive list.
- Passwords: import of KeePass files (KDBX 3.1 and 4 from KeePass, KeePassXC, KeePassDX) with password, key file or both. Groups become tags ("Internet/Shops"), KeePass tags are added, custom and protected fields, one-time codes (otp, TimeOtp, TOTP Seed), password history, attachments and expiry dates come over; the recycle bin is skipped. The summary names skipped entries, attachments that do not fit and converted one-time code secrets. File, password and key file never leave the browser.
- Passwords: export as a KeePass file (KDBX 4, Argon2id with 64 MB, AES-256) with a password of its own and optionally a generated key file; tags become groups, attachments and password history are included.
- Security: Argon2 for KeePass files runs as WebAssembly only in a dedicated worker, the only file the server delivers with WebAssembly allowed; the pages of the app still do not allow it.
- Fix (mail): after deleting or moving a mail the reading pane no longer shows "Not found, or you have no access" or stays at "Loading...". It shows the next mail of the list (the previous one at the end, the empty state when the list is empty), also with several selected mails, the Delete key, the context menu, the button in the reading pane, dragging to a folder and "Mail to inbox". A mail that is still loading when it gets deleted, late answers for a mail that is no longer selected and a list requested before the deletion no longer overwrite the reading pane. A mail that disappears while open (deleted on another device) leads quietly to the next one. The same guard now also applies when deleting a contact while the next one is loading.
- Mail: mails seen before appear at once when switching between them. The browser keeps the last 50 opened mails (at most about 50 MB) in memory only, never on disk, and loads the next and previous mail of the list in the background (not offline and not with data saver); read and flagged come from the list. The server also keeps opened mails for 15 minutes in memory (100 MB in total), so another device or a reload is faster too; marking as read is then only a flag change on the IMAP server. Deleting, moving, emptying a folder, another UIDVALIDITY and signing out drop the stored mails.
- Mail: newly arrived mails open at once. When the server reports new mail in an inbox while the app is in use, it fetches the new unread mails right away (at most the 10 newest, each up to 5 MB, without marking them as read and without loading pictures from the web) and keeps them with the opened mails. The browser loads the 5 newest unread mails of the shown inbox, and of the overview tile "Latest mails", into its memory in the background (only while the page is visible, not offline and not with data saver).

## 0.8.0

- Office: spreadsheets, text documents and presentations open in an office editor in the browser (Euro-Office): XLSX, DOCX, PPTX and ODS, ODT, ODP, with the full toolbar (formulas, charts, pictures, comments, tracked changes, slides and more), versions, conflict check, Ctrl+S and printing as PDF. Double-click opens the editor; "New" offers new spreadsheets, text documents and presentations.
- Office: the editor runs sealed off in a frame without access to cookies, browser storage or the FerrumNix API; files go in and out only through the office page. Nothing is loaded from the network.
- Office: old formats (DOC, RTF, XLS, CSV, PPT) open as well and are saved as a new file in the modern format next to the original ("Name.docx", "Name (2).docx"); the original stays unchanged. CSV can optionally be overwritten as CSV (first sheet only); character set and separator are detected.
- Office: on a phone office files open in a slim read-only view.
- Office: free fonts as in FerrumPix (DejaVu, Liberation, Carlito, Caladea, Noto, Roboto, Open Sans, Lato, Montserrat, Source Sans 3, Source Serif 4, Oswald, Nunito, Inter); own fonts in the folder fonts of the data directory appear in the editor after a restart or when the folder changed. Spell check for German and English.
- Office: the former spreadsheet editor (IronCalc with sheetconv) and text document editor (SuperDoc) are replaced; the image no longer contains sheetconv.
- Watch and bookmarks: the most important actions appear as small icons in each row (and bookmark tile) in front of the "..." button on the computer (open in browser, check now, edit, pause or resume; open, copy address, edit); the menu keeps all commands with labels. Not on the phone.
- Watch: "Open in browser" opens the watched page or the repository releases in a new tab, in the detail panel and the list context menu.
- Accounts: administrators choose per account (their own included) which sections it can use: overview, files, documents, wiki, books, music, bookmarks, watch, mail, contacts, calendar and passwords ("Account sections" in the account list). Disabled sections disappear from the navigation, overview, search and menus and are blocked on the server too, including CardDAV, CalDAV and the bookmark sync. Documents, wiki and books need files; music without files shows only Lyrion. Background work for a disabled section rests (watches, mail fetching into inboxes, calendar reminders). Share links and published sites of an account without files or wiki stop working. Data is never deleted; switching a section on brings everything back.
- Settings: new section "New accounts" with the sections a new account gets.
- Backup: backing up FerrumNix itself leaves out Borg's own state folder and cached archive differences, so the run no longer ends with the warning "file changed while we backed it up".
- Office: the editor opens as a layer above the app instead of a page of its own, so music keeps playing; closing returns to the folder and refreshes it.
- Office: the side bar on the left, the status bar and the player stay visible and usable while the editor is open; switching to another section closes the editor (asking first about unsaved changes).
- Music: outside the music page the player disappears after 15 minutes without music (on computers too); on the music page it always stays.
- Backup: the list of archives and the folders inside an archive are cached on the server (also across restarts). Coming back from a comparison or an archive shows the list at once without asking the repository again; a line shows how old the list is, and "Refresh" in the bar fetches it anew. FerrumNix drops the list after every backup, prune or archive deletion and at the latest after one day, and fetches it again in the background (about a minute after start and right after such a run, one repository at a time, never holding up a backup). While a run uses the repository, the saved list is shown instead of "repository busy".

## 0.7.0

- Viewer and editors share one title bar layout: name on the left, actions on the right, close at the far right.
- Text documents: team features (suggesting mode, accept or reject changes) are hidden.
- Thumbnails show the file icon until the image has loaded, never the browser's broken-image placeholder (files, documents, books, music covers).
- Files: opening an XLSX file goes straight to the spreadsheet editor instead of the viewer without preview.
- Passwords: a private password vault, end-to-end encrypted in the browser (opens with the sign-in password, printable recovery key, optional second factor code, automatic locking). Logins with one-time codes (TOTP from a secret, otpauth link, QR code from an image, pasted screenshot or the camera), secure notes, custom fields, password history, generator for passwords and passphrases, copy with clipboard clearing.
- Passwords: groups, and sharing of single entries or groups with accounts and groups of accounts, read only for recipients; removing a recipient renews the group key.
- Passwords: import from Bitwarden/Vaultwarden JSON, CSV (Bitwarden, Chrome, Firefox, KeePassXC) and authenticator app exports; export encrypted with a password or as Bitwarden JSON.
- Passwords: unlock with fingerprint or face through a passkey per device (WebAuthn with the PRF extension, verified by the server); devices are listed in the vault settings and can be removed.
- Passwords: quick copy of username, password and one-time code straight from the list (buttons on hover, always on the phone, keys u, p and c, row context menu).
- Passwords: encrypted file attachments on entries (own key per file, stored as encrypted files in the data folder, included in the encrypted export; 25 MB per file, 20 per entry, 1 GB per account); recipients of shared entries can view and download them.
- Passwords: duplicate an entry (with attachments, without the password history); recipients copy shared entries into their own vault.
- Passwords: one-time code keys given as hex or plain text are accepted (key format choice with a live code preview, converted on import too); stored as Base32 as before.
- Passwords: a group can only be deleted while it is empty.
- Passwords: deleting a vault for a fresh start is now an administrator action ("Reset password vault" in the account management, the account gets a notice); the self-service delete is gone.
- Installed app: long-pressing the app icon offers a "Passwörter" shortcut straight into the vault.
- Viewer: files without a modification time (mail and vault attachments) no longer fail to open.
- Account: new page "Change password"; a vault is rewrapped in the same step. Administrators are warned before setting the password of an account with a vault.
- Mail: address suggestions in To, Cc and Bcc also include people who wrote to you (no-reply senders left out), shown as "Name <address>".
- Spreadsheets: XLSX files open in a spreadsheet editor in the browser ("Edit" in the viewer and context menu, "New spreadsheet" under New), with formulas, formats, several sheets, versions, conflict check and Ctrl+S. Files with content the editor cannot keep (charts, pictures, comments, pivot tables, validation, filters, protection, macros and more) open read only, with "Edit as copy" saving a new file; smaller losses such as print settings are listed and confirmed before the first save.
- Text documents: DOCX files open in a document editor in the browser ("Edit" in the viewer and context menu, "New text document" under New), page by page with headers and footers, styles, lists, tables, pictures, comments and tracked changes (also a suggesting mode), with versions, conflict check and Ctrl+S. Files with endnotes, embedded objects or sections, subdocuments, macros or document protection open read only with "Edit as copy"; text effects, fallback shapes for old programs and the paragraph formatting around equations are listed and confirmed before the first save. New documents use A4 or Letter by the interface language. On a phone the page fits the width.

## 0.6.0

- Documents: the inbox also takes HEIC, HEIF, AVIF, WebP, BMP and GIF (converted before text recognition) as well as office and text files (DOCX, XLSX, PPTX, ODT, ODS, ODP, RTF, TXT, CSV, TSV, Markdown, JSON, XML, LOG), which become documents with their text for dates, rules and search.
- Search: the text of office files and RTF is searchable; existing files get their text once after the update.
- Thumbnails for camera RAW, videos, HEIC/AVIF, TIFF, ICO, SVG, music covers, office files and MOBI/AZW3 covers; the viewer shows RAW, HEIC and TIFF.
- Image editor in the viewer: rotate (JPEG lossless where possible), flip, crop with a frame and resize, saved as a new file or replacing the original.
- Progress display for long copy, move and delete operations in the files area and on SFTP servers, with cancel.
- Backup: difference view between two archives with restore of single entries; every run records how long its steps took.
- Music player: streams bypass the service worker while online; playback problems are written to the log.
- Keyboard: arrow keys in the two-pane view also go left and right, the reached entry is always fully visible, focus is shown in the accent colour; Delete in the viewer deletes after asking.
- Bookmarks: a click selects, double click, Enter or Open opens the link.
- Page tools stay next to the selection bar when both fit.
- Calendar: all-day row aligned with the day columns, weekends shaded.
- Watch: opening an entry keeps its place in the list.

## 0.5.0

- Keyboard: the arrow keys move through every list and tile grid (files, documents, contacts, bookmarks, watch, music, books, Lyrion, backup, trash, shares, calendar agenda and tasks); Shift with arrows selects a range where several entries can be selected, Enter opens. In the two-pane view Shift with arrows, Page Up, Page Down, Home and End marks a range.
- Two-pane view: the right pane can show a folder on an SFTP server (connections under Settings), copy and move between your files and the server.
- Backup: hourly schedules (every 1 to 12 hours) with an optional time window and keep-hourly pruning; folders on the server can be picked in a dialog.
- Settings: areas are managed under Settings; the files sidebar no longer has entries for areas and backup.
- Page headings and back buttons sit in the page bar.
- Main actions such as save, apply and start are shown in the accent colour; album header buttons wrap to a new row instead of breaking their labels; selected file tiles keep their accent border.
- Phone: the notification list stays inside the screen, the selection bar is shorter.
- Overview: the recently changed tile no longer shows storage lines; the calculator has a plain placeholder.
- Fixed: leaving a settings page could break the app; the first row in the two-pane lists was cut off.

## 0.4.0

- Music: tag editor, converter, tag settings and the album and track menus now work exactly as in FerrumKix (fields, wording, renaming, clearing other tags, merge modes, no trash copies).
- Pages instead of dialogs: an account area (appearance, notifications, offline, devices and app passwords, recovery codes, about), mailboxes, address books, calendar setup, bookmark tools, overview customizing, wiki publishing, music and book folders, tag settings.
- Backup: a details panel for plans with the run history and live log, the common page bar on all backup and settings pages, archives load only after choosing a repository, clear messages when creating a repository fails.
- Navigation: the numbers on the section icons show only what is new since your last visit; the status bar shows what is still open.
- Top bar: the title only takes the space it needs, tool labels drop instead of being cut off.
- Icons sit centred next to the text in all buttons; the folder picker is wider.
- Fixed: leaving the Lyrion view could break the music page.

## 0.3.0

- Desktop: the top bar and the bar above the content are one row that stays in place; a selection takes the whole row. All tool buttons share one look.
- Overview: the search field sits in the top bar instead of a search tile.
- Documents: share a document by link and send it by mail, also without folder rights; view, sort and details tools in the top bar.
- Files: trash and areas are pages of their own; shares, trash, areas and the backup status sit in the files part of the sidebar.
- Transfer to server: copy a folder of your files to a web server over SFTP, with preview, optional deleting and a schedule.
- Backup: defaults per repository for new plans (pruning, exclusions, compression), common exclusions out of the box, switches per plan for catching up when a source returns, prune, compact, check after every backup and a test restore; plan sources can be picked from the files; the self backup leaves out caches and temporary files; clear ssh errors.
- Music: tag editing, settings, conversion and context menus for albums and tracks as in FerrumKix, including cover drag and drop from the desktop or another browser tab; albums of an artist are sorted by year; the player bar on the phone only shows when music played in this session.
- Mail: the action bar above the list stays in place.
- All single-line fields have the same height; action bars under long lists stay reachable at the bottom.
- Clear messages when the server cannot be reached or something is not stored offline.
- Docker: the container gets a user entry for PUID so ssh works; the Synology template sets DNS.

## 0.2.0

- Documents: document types such as invoice, offer or information, set on the document, suggested by rules and usable in storage paths.
- Documents: access is given per tag, correspondent, document type or storage path, with read or edit, instead of through folders.
- Documents: correspondents, tags, document types, storage paths, rules, inboxes, mailboxes and views each have their own page under "Manage".
- Documents: filing always goes through a storage path; the inbox card shows where the document will end up, and a new title renames the file.
- Built-in help: the manual in English and German, opened with F1 or from the account menu.
- Overview: a search tile at the top that searches everything.
- Music and books: administrators can assign folders to all accounts, groups or single accounts; everyone can hide them.
- Music: artists as tiles, albums split across CD folders, interrupted tracks are retried instead of skipped.
- Sharper thumbnails and covers on phones and high resolution screens; a very large tile size for documents and books.
- Watch: duplicate a watch, sort the list.
- Wiki: moving pages shows clear messages, every chapter can be collapsed.
- Settings: a page for areas with access per area.
- Many improvements on the phone: full screen dialogs, the back key in mail, equal bar heights, lists that fill the screen.
- Text recognition works again for PDFs created from mails.

## 0.1.0

- First start: create the administrator account in the browser.
- Sign in with a second factor from an authenticator app, required for administrators.
- One interface for desktop and phone, with the navigation at the bottom on small screens.
- System page with the version and the background jobs.
- Accounts and groups: administrators add people, set passwords, reset the second factor and put people into groups.
- Files: every account has its own area, administrators add shared areas and folders of the server.
- Upload files and whole folders, by button or by dropping them, with progress; new folders, rename, move and copy, also between areas; download single files or folders as ZIP.
- Permissions per folder for people and groups: read, read and write, or manage permissions, passed down to all subfolders.
- Full text search across everything you may read, in file names, text files, Markdown and PDF.
- Viewer for pictures, videos, audio, PDF, text and Markdown, with swiping on the phone.
- Trash: deleted items stay for 30 days and can be restored.
- New look in the style of a cloud drive: folder tree, folders as tiles and files as cards with previews, list view, sorting, a details panel with camera data, right click menu, and quick filters for photos, videos, music and documents.
- The four themes of FerrumPix: dark, light, gray dark and gray light.
- Wiki in your files: write Markdown pages with a live preview, paste or drop pictures right into the page, follow links between pages, see which pages link to the current one, and go back to earlier versions.
- Links between pages follow along when a page or folder is renamed or moved.
- When two people edit the same page, nothing is overwritten without asking.
- Share links for people without an account: for a file or a whole folder, valid for a day, a week, a month or without end, with an optional password, with or without download. On the phone the link goes straight into the share menu.
- My shares lists every link with its views, and lets you extend, protect or revoke it.
- Whoever opens a link sees just what was shared, with previews and the viewer, and nothing else.
- Select several files and folders with checkboxes, select all or invert the selection, and download, copy, move or delete them together. A selection downloads as one ZIP file.
- Drag files and folders onto a folder, the folder tree or the path above the list to move them; hold CTRL to copy.
- Choose the language in the account menu. It follows you to every device, and without a choice FerrumNix speaks the language of the browser.
- A lost password or authenticator can be reset on the server.
- Every night FerrumNix writes a consistent copy of its database into a folder you choose and keeps it for 7 days, so the backup of your server always has a clean copy.
- Documents: everyone gets an inbox folder, and shared inboxes can be added for the household. Files dropped into an inbox are made searchable with text recognition in German and English.
- FerrumNix suggests title, date, correspondent, tags and target folder from your rules and the text of the document; you check the suggestion and file the document with one click.
- Tags for everyone and private tags only you can see, correspondents, and rules with conditions on the text and the file name.
- The Documents view lists all documents with their correspondent, date and tags, with filters and sorting, and the details of any file show and edit its document data.
- A bell in the top bar tells you about new documents in your inboxes.
- Publish a wiki as a website under a name of your choice, in the same reading view as the wiki (page tree in the wiki's order, table of contents, search), set up from the wiki's menu; with write access the site offers an Edit button.
- Published sites can be public, protected by a password, or only for signed-in accounts that may read the folder. Search engines are kept out.
- Every published page has a table of contents and a search, reads well on the phone, and takes its title, date, order and tags from optional lines at the top of the Markdown file.
- New icons for settings, areas and the theme menu.
- Appearance per account like in FerrumPix: four themes, nine accent colors and five levels of accent strength, the same on every device.
- About FerrumNix shows the version, the license, a link to the source code and every project FerrumNix builds on, with its license.
- Settings for administrators: name and public address of the installation, default language and theme, trash and session times, upload limit, versions per file, text recognition, second factor for everyone, password length, share links, and the folder and retention of the nightly database copy.
- Ready for a Synology: the container runs as the user and group you set with PUID and PGID, and a template for the Container Manager is included.
- Mail: each person adds their own IMAP mailboxes. Every 10 minutes FerrumNix collects the mails from a folder of your choice, turns each into a PDF that looks like the original, puts it with all attachments into your inbox and moves the mail to a done folder. Passwords are stored encrypted.
- Notifications on the phone: switch them on in the account menu, and new documents or failed mail fetching show up as a push message.
- Markdown pages in the viewer get a table of contents next to the text.
- Share link right in the selection bar when one item is selected.
- Administrators choose a default accent color for the installation.
- Panels and boxes line up at the same edges.
- Choose the reading width for Markdown pages: narrow, normal or wide.
- New theme blue gray, as in FerrumPix.
- Backup section for administrators: back up folders of the server with Borg to a Hetzner Storage Box, another SSH server or a local folder, on a schedule, with live progress and thinning out of old archives. Existing repositories keep working, one repository for everything or one per folder.
- Browse archives and restore files into a new folder of your files, never overwriting anything.
- SSH keys are created right in the app; passphrases and keys are stored encrypted.
- Bookmarks: your own bookmarks in folders and with tags, notes, title, description and icon fetched automatically, searchable together with your files.
- Import the bookmark file any browser exports, export them again at any time.
- Save a page from your phone through Share, or from the desktop with a bookmarklet.
- Watch GitHub releases: get notified of new versions and have files matching a pattern downloaded into a folder of your files, optionally one subfolder per version; pre-releases on request.
- Watch web pages for changes, limited to a part of the page by CSS selector, optionally only when a keyword appears or disappears, with a history and a side by side comparison of the versions.
- Overview: everything at a glance on one page: new documents in your inboxes, new releases and page changes, the state of the backups, recently changed files with the space used, and for administrators the free space of the server and failed jobs. Turn tiles on or off and put them in your own order.
- Set up the second factor by scanning a QR code; the key to type in and the app link stay.
- Recovery codes: ten one-time codes to sign in when your phone is not at hand, shown once to copy or save as a text file, renewable at any time from the account menu.
- Secrets of the second factor are now stored encrypted.
- Changes made outside FerrumNix, for example in a file manager, show up right away instead of after a few minutes.
- Restoring from the trash brings back the permissions, share links and published sites that were set on the item; while it lies in the trash, none of them work.
- When an account is deleted, administrators choose to keep its files as a shared area or to delete them for good; folders left behind by earlier deletions can be taken over or removed.
- When a name is already taken while moving, copying or uploading, a dialog shows both files side by side and lets you skip, replace, rename or keep both, also for all remaining conflicts at once.
- Edit PDF pages: rotate, delete and reorder pages, save selected pages as a new file, split after every page or at marks, and merge several PDF files into one; replacing the original keeps the old version in the trash.
- Look inside ZIP and TAR archives without downloading them, open pictures, PDF and text right from the archive, extract everything or a selection into a new folder, and save a selection as a ZIP file.
- Saved views for documents: keep a combination of filters under a name, find it in the sidebar with the number of matches, and update it when the filters change.
- Administrators can set their own logo; it shows in the sidebar, on the sign in and share pages, in the browser tab and on published sites.
- Wiki view: mark a folder as a wiki with its own name, read it with a page tree, contents and attached media, jump to any page with Ctrl+Alt+P, edit in place with link suggestions, sort pages by dragging and see broken links. Wikis from LeafWiki keep their titles, order and pictures.
- Markdown reads better everywhere: larger text, more space between lines, code blocks set apart with a copy button, info, tip and warning boxes, and adjustable widths for the page tree and contents.
- Drag the edge of the side panels, details panel and tables of contents to make them wider or narrower; the width is remembered.
- Diagnostics for administrators: a diagnostic log you can switch on in the settings, and a watchdog that always runs and saves a report when FerrumNix gets stuck, with a notification.
- The system page lists log, hang and crash reports to download or delete, and saves a report on request.
- Backup: one switch backs up FerrumNix itself, with all files, the key for its secrets and a fresh copy of the database; the overview warns as long as no plan does it.
- Backup: repositories are checked regularly after scheduled backups, by hand also thoroughly, and a test restore proves that the newest backup can be read. Keep all archives of the last days on top of daily, weekly, monthly and yearly ones.
- Backup: a guide shows step by step how to restore with Borg alone, without FerrumNix.
- Documents: tags and correspondents in the side panel with counts, a date range filter (this year, last year, last 30 days or your own), bulk editing of many documents at once, and rules that match exact phrases, regular expressions or the sender of a mail. In the search, tag:Name and from:Name narrow the results.
- Mailboxes inside your home network only connect on the usual mail ports, unless an administrator sets them up.
- PDF editor: insert pages from other PDF files and pictures, duplicate pages and add blank pages, swap odd and even pages, reverse the order or interleave double-sided scans, select odd, even or a range, undo and redo every step, and zoom the page tiles.
- PDF editor: crop pages by dragging or remove white margins automatically, split pages into halves, set title, author, subject and keywords, and export pages as PNG or JPEG into a folder.
- Read offline in the installed app: make a file, folder, wiki, document, saved view or your bookmarks available offline and read them without a connection; they are kept up to date while you are online and removed when you sign out.
- Changes made while offline that only concern you, such as reading positions, are sent as soon as the connection is back.
- Read e-books right in your files: EPUB, MOBI, AZW3, FB2 and comics as CBZ, with table of contents, search, font, size, spacing and sepia or dark pages, page turning or scrolling, and your reading position kept for every device.
- Bookmarks and highlights with notes in your books, and a new Books library with covers, authors, series, progress and a Continue reading row, also as a tile on the overview.
- Contacts: address books with all the details your phone knows, shareable with other accounts read only or with editing, search, groups, photos, vCard import and export.
- Sync contacts with your phone, tablet and Thunderbird over CardDAV, signed in with a separate app password per device that you can revoke at any time.
- Calendar: several calendars for events and tasks with month, week, day and agenda views, repeating events, reminders as notifications, and calendars shared with other accounts read only or with editing.
- Sync calendars and tasks with your phone and Thunderbird over CalDAV, a birthday calendar from your contacts with a reminder the day before, events linked to documents, and a new Events tile on the overview.
- Mail client for reading: your mailboxes with their folders, search across folders, unread and flagged mails, moving by drag and drop, deleting into the trash folder, attachments with a preview, and an unread count in the sidebar.
- HTML mails are shown in a safe frame; pictures from the web load only on request or for trusted senders, fetched by the server so senders cannot track your device.
- Mail client for writing: new mails, reply, reply all and forward (quoted or as an attachment), simple formatting or plain text, a signature and display name per mailbox, attachments from your computer or from your files, address suggestions, and sending with Ctrl+Enter.
- Drafts are kept on your mail server (saved every 30 seconds and when you close the window), sent mails go to your Sent folder, and the original is marked as answered or forwarded; mailboxes for the mail client no longer need a fetch folder.
- Each folder remembers its view (grid or list) and sorting, on every device, and passes it on to its subfolders.
- Two panes side by side like a classic commander: copy and move between them with F5 and F6, rename, view, edit, new folder and delete with the function keys, or by dragging.
- Two pane view: files dropped from your computer land in the pane (or folder) under the pointer, New works on the active pane, the full context menu is available in both panes, and Tab only switches panes when the focus is in a pane.
- Mail and your other data work together: save attachments straight into your files (with the usual choice when a name is taken), put a mail into a documents inbox as a PDF, add a sender to your contacts, and get address suggestions from all your address books, with a group adding all its members at once.
- Invitations by mail: events with attendees can send invitations, updates and cancellations from one of your mailboxes, and invitations you receive show up as a card where you accept, answer maybe or decline; answers to your own invitations update the attendee in your calendar.
- Music: your folders become albums with covers and tags, played in your browser on the device you use; formats the browser cannot play are converted on the fly, with playlists and the player state kept per account.
- Create an event from a mail, with date, time and place picked up from the text, or link a mail to an existing event; events show their mails and open them again, even after the mail was moved.
- Storage paths for documents: named templates for the whole location and file name (both the old and the paperless placeholders), chosen per document, rule, correspondent or tag; filed documents move along when their details or the template change, and nothing is ever overwritten.
- Duplicates are recognized by their content when they arrive in an inbox, marked with a link to the existing document and can be filtered; the documents view can also show tiles with previews instead of the table.
- The same navigation sits at the top of every sidebar: overview, files, documents, mail, calendar, contacts, wikis, books, music, bookmarks and watch are always one click away; it can be folded away on pages with long sidebars.
- Music by artist, track, genre, year and decade, plus recently added, recently played, most played, top rated and favorites; rate tracks and albums with stars and a heart, plays are counted per account.
- New icons throughout the app, the same family as in FerrumPix; set stars, hearts and flagged mails are filled.
- Edit music tags for whole albums or single files (MP3, FLAC, Ogg, Opus, M4A) with suggestions from folder and file names, clean-up of comments, a preview before writing, and a new cover from your files, an upload or MusicBrainz; old versions go to the trash.
- Convert tracks and albums to MP3, FLAC, Ogg Vorbis or Opus into any folder, with tags and cover, a file name pattern, a queue with progress and cancel, and a notification when done.
- Lyrion Media Server: browse up to three servers with covers, search, sorting and favorites, play their albums in the browser or remote-control a Lyrion player from the player bar.
- Mirror your Lyrion favorites into a folder of your files: only missing and changed tracks are copied, former favorites go to the trash, with progress, cancel and a notification.
- Choose the folders your music library reads; music elsewhere stays out of albums, artists and search, but still plays from your files.
- Four optional helper tiles for the overview: clock and date with the calendar week and a second time zone, weather for a place of your choice (data from Open-Meteo, fetched by the server, which sends only the place), a note saved as a Markdown file in your files, and a calculator with percent and a history. They start switched off; turn them on under Customize.
