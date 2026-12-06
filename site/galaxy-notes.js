// Each row lists the note ID, title, group, opening paragraph, outgoing Markdown links and map position.
window.capsaGalaxyNotes = [
  [
    "trail-guide", "Weekends on foot", "Project",
    "A pocket guide for people who want to spend a Saturday outdoors. The team shares its routes, design choices and print plan here.",
    ["guide-cover", "ridge-walk", "print-run", "map-key"], 0, 0
  ],
  [
    "guide-cover", "Cover design", "Design",
    "We chose the green cover with the mountain photograph. Set the title in white above the ridgeline.",
    [], -0.7, 0.16
  ],
  [
    "print-run", "First print run", "Print",
    "Order 250 copies for the first print run. Keep 20 of them for the people who helped make the guide.",
    [], 0.38, -0.69
  ],
  [
    "proof-deadline", "Proof deadline", "Print",
    "Send the proof to the printer by Friday at noon. Maya will check the map labels on Thursday.",
    [], 0.81, -0.38
  ],
  [
    "ridge-walk", "The ridge walk", "Field",
    "The ridge walk is the opening route in our sample guide. The map and photographs should tell the same story as the route notes.",
    ["trailhead", "ridge-photo", "map-key", "field-notebook"], 0.19, 0.56
  ],
  [
    "ridge-photo", "Mountain photograph", "Design",
    "Use the wide mountain photograph from the ridge walk. Its clear sky leaves room for the white cover title.",
    ["guide-cover", "ridge-walk", "photo-credit"], -0.36, 0.57
  ],
  [
    "map-key", "Map symbols", "Design",
    "A hollow circle marks a meeting place. A solid dot marks a viewpoint. Use these shapes on every route map.",
    ["trailhead", "map-proof"], -0.43, -0.22
  ],
  [
    "trailhead", "Meeting place", "Field",
    "The example walk starts beside the old station clock. Put that landmark in the opening sentence so everyone knows where to meet.",
    ["field-notebook", "meeting-photo"], 0.68, 0.56
  ],
  [
    "field-notebook", "Field notebook", "Field",
    "The field team keeps a short record of each walk. Those notes are the source for landmarks, photo captions and route introductions.",
    ["ridge-walk", "route-copy", "meeting-photo"], 0.46, 0.92
  ],
  [
    "meeting-photo", "Station photograph", "Field",
    "The station photo shows the clock and the entrance together. It belongs beside the meeting-place note.",
    ["trailhead", "photo-credit"], 0.88, 0.18
  ],
  [
    "route-copy", "Opening paragraph", "Field",
    "Start each route with a place a reader can picture. Use the station clock as the example for the ridge walk.",
    ["trailhead", "reader-trial"], 0.82, 0.78
  ],
  [
    "reader-trial", "First reader feedback", "Field",
    "A first-time reader asked for bigger map symbols. Check the printed map with the revised key before sending the final proof.",
    ["map-key", "map-proof"], 0.08, 0.85
  ],
  [
    "map-proof", "Map proof", "Print",
    "Maya will compare the printed symbols with the map key. Record the check before the Friday proof goes out.",
    ["proof-deadline", "map-key", "paper-stock"], 0.48, -0.24
  ],
  [
    "paper-stock", "Paper choice", "Print",
    "Use uncoated paper for the sample guide. It takes pencil notes and keeps the field maps readable in daylight.",
    ["print-run", "printer-brief"], -0.05, -0.77
  ],
  [
    "printer-brief", "Printer brief", "Print",
    "Send the printer the final cover, the approved map proof and the quantity for the first run in one package.",
    ["guide-cover", "map-proof", "print-run", "proof-deadline"], 0.76, -0.71
  ],
  [
    "photo-credit", "Photo credits", "Design",
    "Keep each photographer's credit beside the image it belongs to. The credits page includes the cover and the station photograph.",
    ["ridge-photo", "meeting-photo", "contents"], -0.81, -0.32
  ],
  [
    "contents", "Contents page", "Design",
    "Open with the ridge walk, then introduce the rest of the guide. Place the photo credits next to the publication details.",
    ["ridge-walk", "photo-credit", "printer-brief"], -0.55, -0.66
  ],
  [
    "edition-desk", "Edition desk", "Project",
    "The sample edition follows one guide from field notes to a finished book. Start with the walk list, the page design, the first notebook entry or the printer's proof.",
    ["walk-list", "page-grid", "dawn-sketch", "proof-envelope", "trail-guide", "editorial-clock", "next-edition"], 0.002, 0.197
  ],
  [
    "walk-list", "Walk list", "Project",
    "Give the ridge, canal and orchard walks a chapter each. The ridge opens the guide because its photograph is on the cover.",
    ["ridge-walk", "canal-opening", "orchard-gate", "chapter-order"], -0.092, 0.25
  ],
  [
    "chapter-order", "Chapter order", "Project",
    "Put the canal chapter between the ridge and the orchard. Its long horizontal drawing makes a quiet break between the two hill photographs.",
    ["walk-list", "canal-panorama", "orchard-spread"], -0.172, 0.287
  ],
  [
    "editorial-clock", "Editorial calendar", "Project",
    "Finish the captions on Wednesday so Maya has Thursday for the map. Keep Friday morning free for changes to the proof.",
    ["caption-list", "map-proof", "proof-deadline"], -0.112, 0.346
  ],
  [
    "caption-list", "Caption list", "Project",
    "There are two open captions in the first proof. One needs the name on the old clock face; the other needs the photographer's credit for the canal drawing.",
    ["clock-inscription", "canal-panorama", "photo-credit", "caption-style"], -0.359, 0.308
  ],
  [
    "reader-letter", "A letter from Jo", "Project",
    "Jo tried the guide on the train. She opened the wrong chapter twice because all three chapter tabs looked the same from the edge.",
    ["reader-trial", "edge-tabs", "train-copy"], -0.264, 0.403
  ],
  [
    "train-copy", "Train copy", "Project",
    "Send Jo the second folded dummy. Ask which chapter she can find with one thumb while her other hand holds the train ticket.",
    ["reader-letter", "folded-dummy", "edge-tabs"], -0.541, 0.283
  ],
  [
    "sample-table", "Bookshop sample", "Project",
    "Leave a folded dummy open to the orchard spread at the bookshop. Put a pencil beside the comment slips so readers can mark the page they mean.",
    ["orchard-spread", "folded-dummy", "comment-slips"], -0.468, 0.406
  ],
  [
    "comment-slips", "Comment slips", "Project",
    "Each slip has room for a page number and one question. Pin comments about the same spread together before the next edit.",
    ["sample-table", "reader-letter", "corrections-list"], -0.679, 0.315
  ],
  [
    "corrections-list", "Corrections list", "Project",
    "Change the clock caption on page four and enlarge the meeting-place circle. Tick each of these last two corrections against the printed proof.",
    ["clock-inscription", "map-key", "proof-envelope"], -0.815, 0.057
  ],
  [
    "contributors", "Contributor copies", "Project",
    "Write a name in each of the twenty reserved copies. Use the credits page to check the photographers and the notebook to check the field readers.",
    ["print-run", "photo-credit", "thank-you-note"], -0.856, 0.227
  ],
  [
    "thank-you-note", "Thank-you insert", "Project",
    "Slip a loose blue card into contributor copies. It names the walk or photograph the recipient helped bring into the book.",
    ["contributors", "insert-tray"], -0.945, -0.14
  ],
  [
    "archive-copy", "Archive copy", "Project",
    "Keep one signed proof with the paper swatches and the dated corrections list. Together they explain why this edition looks the way it does.",
    ["proof-envelope", "paper-swatches", "corrections-list", "next-edition"], -1.023, 0.052
  ],
  [
    "next-edition", "Next edition notes", "Project",
    "Start the second edition with Jo's thumb test and the unanswered notes from the bookshop. Keep the first edition's decisions available for comparison.",
    ["archive-copy", "train-copy", "comment-slips", "edition-desk", "contributors"], -1.027, -0.373
  ],
  [
    "page-grid", "Page grid", "Design",
    "Give each route opening a wide picture column and a narrow column for details. Align the first line of the route name with the top of the picture.",
    ["route-copy", "orchard-spread", "type-proof"], -0.213, -0.009
  ],
  [
    "type-proof", "Type sample", "Design",
    "Print the opening paragraph at two sizes on the chosen uncoated stock. Maya circled the larger sample after reading both at arm's length.",
    ["route-copy", "paper-stock", "body-leading"], -0.26, -0.109
  ],
  [
    "body-leading", "Reading lines", "Design",
    "Add one point of space between the lines of route text. The larger gap kept Jo's place when she glanced from the printed page to the map.",
    ["type-proof", "reader-letter"], -0.293, -0.192
  ],
  [
    "edge-tabs", "Chapter tabs", "Design",
    "Cut a ridge, wave and leaf into the three chapter tabs. Jo can tell the chapters apart by their silhouettes when only the edges show.",
    ["reader-letter", "cut-test", "chapter-order"], -0.357, -0.13
  ],
  [
    "clock-detail", "Clock detail crop", "Design",
    "Crop the small station picture around the maker's name and two clock hands. Keep the wider entrance picture beside the route opening.",
    ["meeting-photo", "clock-inscription"], -0.306, -0.381
  ],
  [
    "canal-panorama", "Canal panorama", "Design",
    "Let the canal drawing run across the gutter on the middle opening. Move the lock keeper's blue door away from the fold so its number stays visible.",
    ["blue-door", "gutter-check", "drawing-credit", "canal-bricks", "water-reflection"], -0.412, -0.345
  ],
  [
    "drawing-credit", "Drawing credit", "Design",
    "Put Asha's name underneath the canal panorama in the same size as the image captions. Use her full credit again on the publication page.",
    ["canal-panorama", "photo-credit"], -0.245, -0.576
  ],
  [
    "orchard-spread", "Orchard opening", "Design",
    "Use the blossom sketch on the left page and the gate photograph on the right. The arc of a branch should lead the eye toward the gate number.",
    ["orchard-gate", "blossom-sketch", "chapter-order"], -0.396, -0.522
  ],
  [
    "caption-style", "Caption lettering", "Design",
    "Start every caption with the landmark name in sentence case. Put the photographer on the following line when two pictures share a spread.",
    ["caption-list", "drawing-credit"], -0.231, -0.728
  ],
  [
    "scale-bar", "Map scale bar", "Design",
    "Set the scale bar below the map key with a white margin around it. The trial print showed that a line running under the ticks looked like a second scale.",
    ["map-key", "map-proof"], -0.16, -0.817
  ],
  [
    "legend-card", "Foldout legend", "Design",
    "Repeat the map symbols on the inside back cover. A reader can leave this flap open while looking through the route chapters.",
    ["map-key", "flap-fold"], 0.059, -0.9
  ],
  [
    "locator-dot", "Route locator", "Design",
    "The tiny locator on each opening repeats the route's tab shape. The orchard opening uses a leaf even on a black-and-white proof.",
    ["edge-tabs", "orchard-spread", "black-proof"], -0.084, -0.927
  ],
  [
    "cover-lettering", "Cover lettering", "Design",
    "Raise the white title above the peak and leave the lower picture free. At pocket size the ridge should still read as a single clear line.",
    ["guide-cover", "ridge-photo", "cover-proof"], 0.28, -1.001
  ],
  [
    "ink-pair", "Two-ink pages", "Design",
    "Use dark blue for the route text and a second ink for chapter tabs. Check that the three shapes still stand apart on the single-ink proof.",
    ["edge-tabs", "black-proof"], 0.078, -1.106
  ],
  [
    "dawn-sketch", "Dawn notebook", "Field",
    "Asha drew the station clock before the group arrived. Her sketch caught the little maker's plate that the wide photograph leaves too small to read.",
    ["clock-inscription", "field-notebook", "station-sketch"], -0.002, -0.197
  ],
  [
    "clock-inscription", "Clock inscription", "Field",
    "The maker's plate under the station clock reads Vale Works. Keep those two words together when revising the caption.",
    ["meeting-photo", "clock-detail", "caption-list"], 0.092, -0.25
  ],
  [
    "station-sketch", "Station sketch", "Field",
    "The notebook margin shows the clock above the entrance and three high windows beside it. Give that sketch to the designer as a guide for the photograph crop.",
    ["dawn-sketch", "meeting-photo"], 0.172, -0.287
  ],
  [
    "ridge-palette", "Ridge colour swatch", "Field",
    "The slope in the cover photograph was cooler than the first green ink sample. Hold the swatch against the printed photograph when choosing the cover stock.",
    ["ridge-photo", "paper-swatches"], 0.112, -0.346
  ],
  [
    "ridge-silhouette", "Ridge silhouette", "Field",
    "The notebook drawing singles out a saddle near the left edge of the ridge. Leave it visible when choosing the final crop for the cover.",
    ["ridge-walk", "cover-lettering"], 0.326, -0.342
  ],
  [
    "canal-opening", "The canal chapter", "Field",
    "Begin the canal chapter with the lock keeper's blue door. Its reflection in the still water gives the illustrator a second horizontal line to work with.",
    ["blue-door", "canal-panorama", "field-notebook"], 0.426, -0.335
  ],
  [
    "blue-door", "The blue door", "Field",
    "The door in Asha's drawing has a brass number six. Put the number in the caption so a reader can spot the same door in the wider canal view.",
    ["canal-opening", "canal-panorama"], 0.51, -0.336
  ],
  [
    "canal-bricks", "Lock wall sketch", "Field",
    "Asha marked three courses of brick on the lock wall drawing and left the rest blank. Keep that detail as drawn when reducing the image for print.",
    ["canal-panorama", "drawing-credit"], 0.648, -0.204
  ],
  [
    "water-reflection", "Reflected lettering", "Field",
    "In the water below the lock, the painted boat name reads backwards. Leave the reflection as drawn and identify the boat in the caption.",
    ["canal-opening", "caption-style"], 0.662, -0.349
  ],
  [
    "orchard-gate", "The orchard gate", "Field",
    "The orchard gate carries an oval enamel plate numbered eight. The plate is the first detail named in the orchard chapter.",
    ["orchard-spread", "gate-plate", "blossom-sketch"], 0.815, -0.057
  ],
  [
    "gate-plate", "Enamel gate plate", "Field",
    "The gate plate is cream with a blue rim. Asha sketched its oval separately so the illustrator could keep the rim visible in the small print.",
    ["orchard-gate", "ink-pair"], 0.799, -0.208
  ],
  [
    "blossom-sketch", "Blossom sketch", "Field",
    "Keep the pencilled date below the orchard branch. The blossom belongs to the April visit, while the facing photograph was taken in September.",
    ["orchard-spread", "orchard-september"], 0.955, -0.003
  ],
  [
    "orchard-september", "September contact sheet", "Field",
    "Use the September frame with the whole gate and its shadow. Its low light pairs better with the April pencil sketch than the midday frame.",
    ["orchard-gate", "blossom-sketch", "contact-sheet"], 1.013, 0.152
  ],
  [
    "contact-sheet", "Contact sheet marks", "Field",
    "Asha put a blue square around pictures cleared for the guide and a pencil dot on possible alternates. Copy the marked frame numbers into the caption list.",
    ["caption-list", "photo-credit", "ridge-photo", "ridge-silhouette", "ridge-palette"], 1.027, 0.373
  ],
  [
    "proof-envelope", "Proof envelope", "Print",
    "Mark the envelope with the edition date and put the signed spread on top. The printer should be able to find the last corrections without unfolding the cover sample.",
    ["proof-deadline", "corrections-list", "printer-brief", "archive-copy", "press-sheet"], 0.215, 0.011
  ],
  [
    "folded-dummy", "Folded dummy", "Print",
    "Fold a blank copy at the final pocket size and paste in the orchard opening. Give Jo this copy for the one-handed chapter test.",
    ["train-copy", "orchard-spread", "flap-fold"], 0.265, 0.119
  ],
  [
    "cut-test", "Tab cutting test", "Print",
    "Make one cut sample for the ridge, wave and leaf. Round off the small points that catch on the fabric pocket in the dummy test.",
    ["edge-tabs", "folded-dummy"], 0.298, 0.21
  ],
  [
    "gutter-check", "Gutter check", "Print",
    "Fold the canal proof and look at the blue door across the join. Its brass number must sit fully on the right-hand page of the folded copy.",
    ["canal-panorama", "blue-door", "trim-cross"], 0.31, 0.311
  ],
  [
    "paper-swatches", "Paper swatches", "Print",
    "Keep the warm white and neutral white samples in the proof envelope. Write the stock name on the back before comparing the ridge greens.",
    ["paper-stock", "ridge-palette"], 0.4, 0.252
  ],
  [
    "insert-tray", "Packing tray", "Print",
    "Set out the twenty blue thank-you cards in a separate tray. The packing list pairs one card with each reserved contributor copy.",
    ["thank-you-note", "contributors", "packing-count"], 0.344, 0.476
  ],
  [
    "flap-fold", "Back flap test", "Print",
    "Crease the back flap on the dummy and check the symbols with the cover folded out. Move the last symbol inward if the crease cuts through it.",
    ["legend-card", "folded-dummy"], 0.31, 0.585
  ],
  [
    "black-proof", "Black-only proof", "Print",
    "Run the tabs and the locator on a black-only sheet. Their outlines need to identify all three chapters when the spot ink is absent.",
    ["locator-dot", "ink-pair", "scale-bar"], 0.186, 0.713
  ],
  [
    "cover-proof", "Pocket cover proof", "Print",
    "Print the cover at its actual pocket size and pin it next to the enlarged sample. Approve the small version before releasing the cover artwork.",
    ["cover-lettering", "guide-cover", "printer-brief"], 0.317, 0.724
  ],
  [
    "packing-count", "Packing count", "Print",
    "Set aside the twenty contributor copies first and pack the remaining 230 in the general stock boxes. Mark both counts on the delivery slip.",
    ["print-run", "contributors", "delivery-slip"], 0.228, 0.855
  ],
  [
    "delivery-slip", "Delivery slip", "Print",
    "List the stock boxes and contributor parcel on separate lines. Leave a space beside each for the bookshop to record what arrived.",
    ["packing-count", "sample-table"], -0.147, 0.948
  ],
  [
    "trim-cross", "Trim crosses", "Print",
    "Place the trim crosses outside the finished page. Check the folded map at the trim line before the printer cuts the full stack.",
    ["map-proof", "folded-dummy"], 0.015, 1.014
  ],
  [
    "press-sheet", "First press sheet", "Print",
    "Keep the first approved sheet with the cover proof. It gives the printer a colour reference if the sample guide goes back on press.",
    ["cover-proof", "paper-swatches", "archive-copy"], -0.401, 1.033
  ]
];
