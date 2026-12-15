// Every icon in the dashboard, drawn pixel by pixel. One character is one
// pixel; '.' is transparent and 'T' is filled in with a term's color.

const PALETTE = {
  k: "#000000", w: "#ffffff", g: "#808080", s: "#c0c0c0", x: "#dfdfdf",
  n: "#000080", b: "#0000ff", D: "#0000aa", t: "#008080", c: "#00ffff",
  y: "#ffff00", o: "#808000", p: "#ffffc8", r: "#ff0000", m: "#800000",
  e: "#008000", l: "#00ff00", a: "#804000", h: "#d09040",
};

const PAPER = (fill, mark) => {
  const rows = [
    "................",
    "..kkkkkkkkkkkk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kffffffffffk..",
    "..kkkkkkkkkkkk..",
    "................",
    "................",
  ].map((r) => r.replaceAll("f", fill));
  return over(rows, mark, 4, 3);
};

const ENVELOPE = (fill) => [
  "................",
  "................",
  ".kkkkkkkkkkkkkk.",
  ".kffffffffffffk.",
  ".kkffffffffffkk.",
  ".kfkffffffffkfk.",
  ".kffkffffffkffk.",
  ".kfffkffffkfffk.",
  ".kffffkffkffffk.",
  ".kfffkfkkfkfffk.",
  ".kffkffffffkffk.",
  ".kfkffffffffkfk.",
  ".kkkkkkkkkkkkkk.",
  "................",
  "................",
  "................",
].map((r) => r.replaceAll("f", fill));

const BADGE_YES = [
  ".....kk.",
  "....kllk",
  ".kkkllk.",
  "kllllk..",
  ".kllk...",
  "..kk....",
];
const BADGE_NO = [
  ".kk..kk.",
  "krrkkrrk",
  ".krrrrk.",
  ".krrrrk.",
  "krrkkrrk",
  ".kk..kk.",
];

// What each kind of node has on its screen, 8 by 6.
const SCREENS = {
  follower: ["kkkkkkkk", "klllkkkk", "kkkkkkkk", "klllllkk", "kkkkkkkk", "kllkkkkk"],
  candidate: ["wwbbbbww", "wbbwwbbw", "wwwwbbww", "wwwbbwww", "wwwwwwww", "wwwbbwww"],
  leader: ["nnnnnnnn", "ynnyynny", "yynyynyy", "yyyyyyyy", "nyyyyyyn", "nnnnnnnn"],
  down: ["DDDDDDDD", "DwwwwwwD", "DDDDDDDD", "DwwwwDDD", "DDDDDDDD", "DDDDDDDD"],
};

const COMPUTER = (screen) =>
  over(
    [
      "..gggggggggggg..",
      ".gwwwwwwwwwwwwk.",
      ".gwkkkkkkkkkksk.",
      ".gwk........ksk.",
      ".gwk........ksk.",
      ".gwk........ksk.",
      ".gwk........ksk.",
      ".gwk........ksk.",
      ".gwk........ksk.",
      ".gwkkkkkkkkkksk.",
      ".gsssssssssslsk.",
      ".kkkkkkkkkkkkkk.",
      "...gssssssssk...",
      ".gwwwwwwwwwwwwk.",
      ".gssssssssggssk.",
      ".kkkkkkkkkkkkkk.",
    ],
    SCREENS[screen],
    4,
    3,
  );

const COMPUTER_32 = (screen) =>
  over(
    [
      "...gggggggggggggggggggggggggg...",
      "..gxxxxxxxxxxxxxxxxxxxxxxxxxxk..",
      "..gxwwwwwwwwwwwwwwwwwwwwwwwsgk..",
      "..gxwsssssssssssssssssssssssgk..",
      "..gxwsgggggggggggggggggggwssgk..",
      "..gxwsgkkkkkkkkkkkkkkkkkkwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgk................kwssgk..",
      "..gxwsgkkkkkkkkkkkkkkkkkkwssgk..",
      "..gxwswwwwwwwwwwwwwwwwwwwwssgk..",
      "..gxwssssssssssssssssssllsssgk..",
      "..ggggggggggggggggggggggggggkk..",
      "...kkkkkkkkkkkkkkkkkkkkkkkkkk...",
      "........gxsssssssssssgk.........",
      ".gggggggggggggggggggggggggggggg.",
      ".gxxxxxxxxxxxxxxxxxxxxxxxxxxxxk.",
      ".gxsssssssssssssssssssssssssgsk.",
      ".gxseessssssssssskkkkkkkkkksgsk.",
      ".gxsssssssssssssswwwwwwwwwwsgsk.",
      ".gxsssssssssssssssssssssssssgsk.",
      ".ggggggggggggggggggggggggggggkk.",
      "..kkkkkkkkkkkkkkkkkkkkkkkkkkkk..",
    ],
    double(SCREENS[screen]),
    8,
    6,
  );

const GRIDS = {
  // Messages.
  heart: [
    "................",
    "................",
    "...kkk....kkk...",
    "..krrrk..krrrk..",
    ".krwwrrkkrrrrrk.",
    ".krwrrrrrrrrrmk.",
    ".krrrrrrrrrrrmk.",
    ".krrrrrrrrrrrmk.",
    "..krrrrrrrrrmk..",
    "...krrrrrrrmk...",
    "....krrrrrmk....",
    ".....krrrmk.....",
    "......krmk......",
    ".......kk.......",
    "................",
    "................",
  ],
  entries: [
    "..kkkkkkkkk.....",
    "..kwwwwwwwkk....",
    "..kwwwwwwwkwk...",
    "..kwkkkkwwkkkk..",
    "..kwwwwwwwwwwk..",
    "..kwkkkkkkkkwk..",
    "..kwkTTTTTTkwk..",
    "..kwkTTTTTTkwk..",
    "..kwkTTTTTTkwk..",
    "..kwkTTTTTTkwk..",
    "..kwkTTTTTTkwk..",
    "..kwkTTTTTTkwk..",
    "..kwkkkkkkkkwk..",
    "..kwwwwwwwwwwk..",
    "..kkkkkkkkkkkk..",
    "................",
  ],
  tick: [
    "................",
    "................",
    "................",
    "...........kk...",
    "..........kllk..",
    ".........kllk...",
    "...kk...kllk....",
    "..kllk.kllk.....",
    "...kllkllk......",
    "....kllek.......",
    ".....kek........",
    "......k.........",
    "................",
    "................",
    "................",
    "................",
  ],
  cross: [
    "................",
    "................",
    "...kk....kk.....",
    "..krrk..krrk....",
    "...krrkkrrk.....",
    "....krrrrk......",
    ".....krrk.......",
    "....krrrrk......",
    "...krrkkrrk.....",
    "..krrk..krrk....",
    "...kk....kk.....",
    "................",
    "................",
    "................",
    "................",
    "................",
  ],
  "vote-ask": PAPER("w", [
    "..bbbb..",
    ".bb..bb.",
    ".....bb.",
    "....bb..",
    "...bb...",
    "...bb...",
    "........",
    "...bb...",
    "...bb...",
  ]),
  "vote-yes": PAPER("p", [
    "........",
    ".......e",
    "......ee",
    ".e...ee.",
    ".ee.ee..",
    "..eee...",
    "...e....",
    "........",
    "kkkkkkkk",
  ]),
  "vote-no": PAPER("p", [
    "........",
    ".rr..rr.",
    "..rrrr..",
    "...rr...",
    "..rrrr..",
    ".rr..rr.",
    "........",
    "........",
    "kkkkkkkk",
  ]),
  snapshot: [
    "................",
    ".kkkkkkkkkkkkkk.",
    ".knkwwwwwwwwknk.",
    ".knkwrrrrrrwknk.",
    ".knkwwwwwwwwknk.",
    ".knkwggggggwknk.",
    ".knkwwwwwwwwknk.",
    ".knnkkkkkkkknnk.",
    ".knnnnnnnnnnnnk.",
    ".knnkkkkkkkknnk.",
    ".knnkssssknknnk.",
    ".knnkssssknknnk.",
    ".knnkssssknknnk.",
    ".kknkssssknknnk.",
    "..kkkkkkkkkkkkk.",
    "................",
  ],
  mail: ENVELOPE("p"),
  "mail-yes": over(ENVELOPE("w"), BADGE_YES, 8, 8),
  "mail-no": over(ENVELOPE("w"), BADGE_NO, 8, 8),
  lost: [
    "......k.........",
    "..k...kk...kk...",
    "..kkk.krk.kyk...",
    "...kykkyrkyyk...",
    "...kyyyyyyyk....",
    ".kkkyyrrryyykkk.",
    "..kyyrrrrryyyk..",
    "...kyrrwrrryk...",
    "..kyyrrrrryyk...",
    ".kyyyyrrryyyyk..",
    ".kkkkyyyyyykkkk.",
    "....kykkyykyk...",
    "...kyk..kyk.kk..",
    "...kk...kk......",
    "........k.......",
    "................",
  ],

  // Nodes.
  follower: COMPUTER("follower"),
  candidate: COMPUTER("candidate"),
  leader: COMPUTER("leader"),
  down: COMPUTER("down"),

  // Windows and dialogs.
  raft: [
    ".......k........",
    ".......kk.......",
    ".......kwk......",
    ".......kwwk.....",
    ".......kwwwk....",
    ".......krrrrk...",
    ".......kwwwwwk..",
    ".......kwwwwwwk.",
    ".......kkkkkkkk.",
    ".......k........",
    ".kkkk.kkkk.kkkk.",
    "kahhakahhakahhak",
    "kahhakahhakahhak",
    "ckkkkckkkkckkkkc",
    "tccttcctccttccct",
    "tttttttttttttttt",
  ],
  guide: [
    "................",
    "..kkkkkkkkkkk...",
    ".kyyyyyyyyyykk..",
    ".kyynnnnnyyykwk.",
    ".kynnyyynnyykwk.",
    ".kyyyyyynnyykwk.",
    ".kyyyyynnyyykwk.",
    ".kyyyynnyyyykwk.",
    ".kyyyynnyyyykwk.",
    ".kyyyyyyyyyykwk.",
    ".kyyyynnyyyykwk.",
    ".kyyyyyyyyyykwk.",
    ".kkkkkkkkkkkkwk.",
    "..kwwwwwwwwwwwk.",
    "...kkkkkkkkkkkk.",
    "................",
  ],
  log: [
    "................",
    "..kkkkkkkkkkkk..",
    ".kskskwwwwwwwwk.",
    ".kkkkkwggggggwk.",
    ".kskskwwwwwwwwk.",
    ".kkkkkwggggwwwk.",
    ".kskskwwwwwwwwk.",
    ".kkkkkwggggggwk.",
    ".kskskwwwwwwwwk.",
    ".kkkkkwgggwwwwk.",
    ".kskskwwwwwwwwk.",
    ".kkkkkwgggggwwk.",
    ".kskskwwwwwwwwk.",
    "..kkkkkkkkkkkk..",
    "................",
    "................",
  ],
  clock: [
    "................",
    ".....kkkkkk.....",
    "...kkwwwwwwkk...",
    "..kwwwwnnwwwwk..",
    "..kwwwwwwwwwwk..",
    ".kwwwwwwkwwwwwk.",
    ".kwwwwwwkwwwwwk.",
    ".kwnwwwwkwwwnwk.",
    ".kwnwwwwkkkwnwk.",
    ".kwwwwwwwwwwwwk.",
    ".kwwwwwwwwwwwwk.",
    "..kwwwwwwwwwwk..",
    "..kwwwwnnwwwwk..",
    "...kkwwwwwwkk...",
    ".....kkkkkk.....",
    "................",
  ],
  legend: [
    "................",
    ".kkkkkkk........",
    ".kwwwwwk.kkkkk..",
    ".kwrrrwk........",
    ".kwrrrwk.kkkk...",
    ".kwwwwwk........",
    ".kkkkkkk........",
    "................",
    ".kkkkkkk........",
    ".kwwwwwk.kkkkk..",
    ".kwbbbwk........",
    ".kwbbbwk.kkk....",
    ".kwwwwwk........",
    ".kkkkkkk........",
    "................",
    "................",
  ],
  readme: [
    "................",
    "...kkkkkkkkkk...",
    "..kcwcwcwcwcwk..",
    "..kcccccccccck..",
    "..kwwwwwwwwwwk..",
    "..kwggggggggwk..",
    "..kwwwwwwwwwwk..",
    "..kwggggggwwwk..",
    "..kwwwwwwwwwwk..",
    "..kwggggggggwk..",
    "..kwwwwwwwwwwk..",
    "..kwggggwwwwwk..",
    "..kwwwwwwwwwwk..",
    "..kkkkkkkkkkkk..",
    "................",
    "................",
  ],
  windows: [
    "................",
    ".kkkkkkkkkk.....",
    ".knnnnnnnnk.....",
    ".kwwwwwwwwk.....",
    ".kwwwkkkkkkkkkk.",
    ".kwwwknnnnnnnnk.",
    ".kwwwkwwwwwwwwk.",
    ".kwwwkwwwwwwwwk.",
    ".kkkkkwwwwwwwwk.",
    ".....kwwwwwwwwk.",
    ".....kwwwwwwwwk.",
    ".....kwwwwwwwwk.",
    ".....kkkkkkkkkk.",
    "................",
    "................",
    "................",
  ],
  shutdown: [
    "................",
    ".......kk.......",
    "...kk..rr..kk...",
    "..krrk.rr.krrk..",
    ".krrk..rr..krrk.",
    ".krk...rr...krk.",
    "krrk...rr...krrk",
    "krk....kk....krk",
    "krk..........krk",
    "krrk........krrk",
    ".krk........krk.",
    ".krrk......krrk.",
    "..krrrkkkkrrrk..",
    "...kkrrrrrrkk...",
    ".....kkkkkk.....",
    "................",
  ],
  leadership: [
    "................",
    "................",
    ".k.....kk.....k.",
    "kyk...kyyk...kyk",
    "kyyk..kyyk..kyyk",
    "kyyykkyyyykkyyyk",
    "kyyyyyyyyyyyyyyk",
    ".kyyyyyyyyyyyyk.",
    ".kyyyyyyyyyyyok.",
    ".kkkkkkkkkkkkkk.",
    ".kyyryybbyyryok.",
    ".kkkkkkkkkkkkkk.",
    "................",
    "................",
    "................",
    "................",
  ],
  warning: [
    ".......kk.......",
    "......kyyk......",
    "......kyyk......",
    ".....kyyyyk.....",
    ".....kykkyk.....",
    "....kyykkyyk....",
    "....kyykkyyk....",
    "...kyyykkyyyk...",
    "...kyyykkyyyk...",
    "..kyyyykkyyyyk..",
    "..kyyyyyyyyyyk..",
    ".kyyyyykkyyyyyk.",
    ".kyyyyykkyyyyyk.",
    "kyyyyyyyyyyyyyyk",
    "kkkkkkkkkkkkkkkk",
    "................",
  ],
  link: [
    "................",
    "..kkkkkkkkk.....",
    "..kwwwwwwwkk....",
    "..kwwbbbbwkwk...",
    "..kwbctbebkkkk..",
    "..kbcceebbbwwk..",
    "..kbceeebcbwwk..",
    "..kbbeebccbwwk..",
    "..kbbbebbcbwwk..",
    "..kwbbbebbwwwk..",
    "..kwwbbbbwwwwk..",
    "..kwwwwwwwwwwk..",
    "..kwwwwwwwwwwk..",
    "..kwwwwwwwwwwk..",
    "..kkkkkkkkkkkk..",
    "................",
  ],
  paused: [
    "................",
    "................",
    "................",
    "...kkk....kkk...",
    "...kyk....kyk...",
    "...kyk....kyk...",
    "...kyk....kyk...",
    "...kyk....kyk...",
    "...kyk....kyk...",
    "...kyk....kyk...",
    "...kyk....kyk...",
    "...kyk....kyk...",
    "...kkk....kkk...",
    "................",
    "................",
    "................",
  ],
  running: [
    "................",
    "................",
    "....kk..........",
    "....klk.........",
    "....kllk........",
    "....klllk.......",
    "....kllllk......",
    "....klllllk.....",
    "....klllllk.....",
    "....kllllk......",
    "....klllk.......",
    "....kllk........",
    "....klk.........",
    "....kk..........",
    "................",
    "................",
  ],
  hourglass: [
    "...kkkkkkkkkk...",
    "...kyyyyyyyyk...",
    "...kkkkkkkkkk...",
    "....kwwwwwwk....",
    "....kwtwtwwk....",
    "....kwwtwtwk....",
    ".....kwtwwk.....",
    "......kttk......",
    "......kwwk......",
    ".....kwwtwk.....",
    "....kwwwwwwk....",
    "....kwwtwwwk....",
    "....kwtwtwtk....",
    "...kkkkkkkkkk...",
    "...kyyyyyyyyk...",
    "...kkkkkkkkkk...",
  ],

  // Large icons, for the desktop and dialogs.
  "follower-32": COMPUTER_32("follower"),
  "candidate-32": COMPUTER_32("candidate"),
  "leader-32": COMPUTER_32("leader"),
  "down-32": COMPUTER_32("down"),
};
// The remaining large icons are the small ones drawn at double size, which is
// what the system itself did when an icon had no large version.
for (const name of ["raft", "guide", "log", "mail", "readme", "link", "warning", "shutdown", "clock"]) {
  GRIDS[`${name}-32`] = double(GRIDS[name]);
}

function over(base, mark, x, y) {
  return base.map((row, j) => {
    const m = mark[j - y];
    if (!m) return row;
    const cut = [...m].map((ch, i) => (ch === "." ? row[x + i] : ch)).join("");
    return row.slice(0, x) + cut + row.slice(x + m.length);
  });
}

function double(rows) {
  return rows.flatMap((r) => {
    const wide = [...r].map((ch) => ch + ch).join("");
    return [wide, wide];
  });
}

const sprites = new Map();

/** Returns a canvas holding the icon, with 'T' pixels in tint. */
export function sprite(name, tint = "#000080") {
  const key = name + tint;
  let cv = sprites.get(key);
  if (cv) return cv;
  const rows = GRIDS[name];
  if (!rows) throw new Error(`no icon called ${name}`);
  cv = document.createElement("canvas");
  cv.width = rows[0].length;
  cv.height = rows.length;
  const g = cv.getContext("2d");
  rows.forEach((row, y) =>
    [...row].forEach((ch, x) => {
      if (ch === ".") return;
      g.fillStyle = ch === "T" ? tint : PALETTE[ch];
      g.fillRect(x, y, 1, 1);
    }),
  );
  sprites.set(key, cv);
  return cv;
}

const urls = new Map();

function url(name) {
  if (!urls.has(name)) urls.set(name, sprite(name).toDataURL());
  return urls.get(name);
}

/** Points an <img> at an icon. */
export function setIcon(img, name) {
  if (img.dataset.icon === name && img.src) return;
  img.dataset.icon = name;
  img.src = url(name);
}

/** Creates a decorative <img> for an icon. */
export function icon(name) {
  const img = document.createElement("img");
  img.alt = "";
  img.className = "icon";
  img.width = GRIDS[name][0].length;
  img.height = GRIDS[name].length;
  img.draggable = false;
  setIcon(img, name);
  return img;
}

/** Fills in every <img data-icon="name"> under root. */
export function hydrate(root = document) {
  for (const img of root.querySelectorAll("img[data-icon]")) {
    const name = img.dataset.icon;
    img.width = GRIDS[name][0].length;
    img.height = GRIDS[name].length;
    img.draggable = false;
    img.classList.add("icon");
    img.src = url(name);
  }
}

export const names = Object.keys(GRIDS);

/** Names of icons whose rows are not all the same length (should be none). */
export const malformed = names.filter((n) => GRIDS[n].some((r) => r.length !== GRIDS[n][0].length));
