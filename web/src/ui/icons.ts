// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The icons: the inner SVG of each, on a 24px grid. Constants in the bundle, never data.
export const ICONS = {
  spend: '<path d="M3 3v16a2 2 0 0 0 2 2h16"/><path d="m7 15 4-4 3 3 6-6"/>',
  ops: '<path d="m12 3 9 4.5-9 4.5-9-4.5z"/><path d="m3 12 9 4.5 9-4.5"/><path d="m3 16.5 9 4.5 9-4.5"/>',
  model: '<path d="M21 8 12 3 3 8v8l9 5 9-5z"/><path d="m3 8 9 5 9-5"/><path d="M12 13v8"/>',
  // A vendor is a company: a building with its annex, on its ground line.
  vendor: '<path d="M4 21V6a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v15"/><path d="M16 9h2a2 2 0 0 1 2 2v10"/><path d="M2.5 21h19"/><path d="M8 8.5h4M8 13h4"/><path d="M10 21v-3.5"/>',
  calls: '<path d="M3 12h4l3-8 4 16 3-8h4"/>',
  prompt: '<path d="M21 15a2 2 0 0 1-2 2H8l-5 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/><path d="M8 8h8M8 12h5"/>',
  eval: '<path d="M9 3h6M10 3v6.5L4.6 18.4A1.7 1.7 0 0 0 6 21h12a1.7 1.7 0 0 0 1.4-2.6L14 9.5V3"/><path d="M7 15h10"/>',
  label: '<path d="M3 5a2 2 0 0 1 2-2h6.2a2 2 0 0 1 1.4.6l8.2 8.2a2 2 0 0 1 0 2.8l-6.2 6.2a2 2 0 0 1-2.8 0L3.6 12.6A2 2 0 0 1 3 11.2z"/><circle cx="8" cy="8" r="1.2"/>',
  settings: '<path d="M4 6h9M17 6h3M4 12h3M11 12h9M4 18h11M19 18h1"/><circle cx="15" cy="6" r="2"/><circle cx="9" cy="12" r="2"/><circle cx="17" cy="18" r="2"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>',
  moon: '<path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z"/>',
  chev: '<path d="m6 9 6 6 6-6"/>',
  chevr: '<path d="m9 6 6 6-6 6"/>',
  x: '<path d="M18 6 6 18M6 6l12 12"/>',
  trash: '<path d="M4 7h16M10 11v6M14 11v6"/><path d="M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12"/><path d="M9 7V4h6v3"/>',
  check: '<path d="M20 6 9 17l-5-5"/>',
  cal: '<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M3 10h18M8 3v4M16 3v4"/>',
  lock: '<rect x="4" y="11" width="16" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>',
  fallback: '<path d="M5 4v7a4 4 0 0 0 4 4h10"/><path d="m15 11 4 4-4 4"/>',
  down: '<path d="M12 4v14"/><path d="m6 12 6 6 6-6"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>',
  hist: '<circle cx="12" cy="12" r="3"/><path d="M12 3v6M12 15v6"/>',
  undo: '<path d="M9 14 4 9l5-5"/><path d="M4 9h11a5 5 0 0 1 0 10h-4"/>',
  more: '<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>',
  bot: '<rect x="4" y="8" width="16" height="12" rx="3"/><path d="M12 4v4M9 13v2M15 13v2"/>',
  user: '<circle cx="12" cy="8" r="3.5"/><path d="M5 20a7 7 0 0 1 14 0"/>',
  sync: '<path d="M20 11a8 8 0 0 0-14.9-3.5L4 9"/><path d="M4 4v5h5"/><path d="M4 13a8 8 0 0 0 14.9 3.5L20 15"/><path d="M20 20v-5h-5"/>',
  copy: '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1"/>',
  logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="m16 17 5-5-5-5"/><path d="M21 12H9"/>',
  key: '<circle cx="7.5" cy="15.5" r="4.5"/><path d="m10.7 12.3 9.8-9.8M17 6l3 3M14.5 8.5l2 2"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  // The icons the screens after the foundation name; docs/web.md says which screen uses which.
  budget: '<path d="M5 7.5 15.5 4l1.2 3.5"/><rect x="3" y="7.5" width="18" height="13" rx="2"/><path d="M21 11h-3.5a3 3 0 0 0 0 6H21"/><path d="M17.5 14h.01"/>',
  gauge: '<path d="M5.6 18.4a9 9 0 1 1 12.8 0"/><path d="m13.1 12.9 3.4-3.4"/><circle cx="12" cy="14" r="1.6"/>',
  flask: '<path d="M9 3h6M10 3v5.3a6.5 6.5 0 1 0 4 0V3"/><path d="M5.6 15h12.8"/>',
  scale: '<path d="M12 3v18M8 21h8M5 7h14"/><path d="m5 7-3 7a3 3 0 0 0 6 0z"/><path d="m19 7-3 7a3 3 0 0 0 6 0z"/>',
  table: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9.5h18M3 14.5h18M9.5 9.5V20"/>',
  book: '<path d="M5 19V5a2 2 0 0 1 2-2h12v18H7a2 2 0 0 1-2-2 2 2 0 0 1 2-2h12"/><path d="M9 7.5h6"/>',
  users: '<circle cx="9" cy="8" r="3.5"/><path d="M3 20a6 6 0 0 1 12 0"/><path d="M15.5 4.6a3.5 3.5 0 0 1 0 6.8"/><path d="M17.5 14.4A6 6 0 0 1 21 20"/>',
  chart: '<rect x="4" y="12" width="4" height="8" rx="1"/><rect x="10" y="5" width="4" height="15" rx="1"/><rect x="16" y="9" width="4" height="11" rx="1"/>',
  bell: '<path d="M12 3v2"/><path d="M6 15v-4a6 6 0 0 1 12 0v4l2 3H4z"/><path d="M10 21h4"/>',
  layers: '<rect x="3" y="11" width="11" height="10" rx="1.5"/><path d="M6.5 11V8.5A1.5 1.5 0 0 1 8 7h8.5A1.5 1.5 0 0 1 18 8.5V16a1.5 1.5 0 0 1-1.5 1.5H14"/><path d="M10.5 7V4.5A1.5 1.5 0 0 1 12 3h7.5A1.5 1.5 0 0 1 21 4.5V12a1.5 1.5 0 0 1-1.5 1.5H18"/>',
  stack: '<rect x="3" y="13" width="8" height="8" rx="1"/><rect x="13" y="13" width="8" height="8" rx="1"/><rect x="8" y="4" width="8" height="8" rx="1"/>',
  pulse: '<path d="M2 13h4.5L8 10l1.5 3H11l2-9 2.5 16 2-7H22"/>',
  // The refreshed kit's icons: the home page, the measure chips, a list's toolbar, the peek and the kit page.
  home: '<path d="M3 10.5 12 3l9 7.5V20a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  // A cost is one coin with its sign. A pile of coins read as the vendor's and the operation's piles beside it.
  coin: '<circle cx="12" cy="12" r="9"/><path d="M14.7 9.6c-.4-.9-1.4-1.5-2.7-1.5-1.6 0-2.7.8-2.7 1.9 0 2.4 5.4 1.3 5.4 3.9 0 1.2-1.1 2-2.7 2-1.3 0-2.3-.6-2.7-1.5"/><path d="M12 6v2.1M12 15.9V18"/>',
  columns: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16M15 4v16"/>',
  filter: '<path d="M4 6h16M7 12h10M10 18h4"/>',
  expand: '<path d="M14 4h6v6M20 4l-7 7M10 20H4v-6M4 20l7-7"/>',
  terminal: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3M13 15h4"/>',
  grid: '<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>',
  'check-circle': '<circle cx="12" cy="12" r="9"/><path d="m8 12.5 2.8 2.8L16 9.5"/>',
  'x-circle': '<circle cx="12" cy="12" r="9"/><path d="m9 9 6 6M15 9l-6 6"/>',
  'dash-circle': '<circle cx="12" cy="12" r="9"/><path d="M8 12h8"/>',
  spinner: '<path d="M12 3a9 9 0 1 0 9 9"/>',
  // A link that leaves the app, a row that opens, a warning, a tool call, tokens, a list's rows and the inbox.
  ext: '<path d="M7 17 17 7M8 7h9v9"/>',
  arrow: '<path d="M5 12h14M13 6l6 6-6 6"/>',
  warn: '<path d="M12 4 2.5 20h19z"/><path d="M12 10v4M12 17h.01"/>',
  tool: '<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94z"/>',
  // Tokens are pieces of text: a letter, as large as the icon, so a chip's 12px still draws it.
  tokens: '<path d="M5 8V5h14v3"/><path d="M12 5v14"/><path d="M9 19h6"/>',
  rows: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9.5h18M3 14.5h18"/>',
  inbox: '<path d="M3 13h5l1.5 3h5l1.5-3h5"/><path d="M5.5 5h13L21 13v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-5z"/>',
  // The icons of a trace's page: a step tree's three views, a link to copy, the way back from a peek that covers
  // its list, and a trace.
  tree: '<path d="M8 6h13M8 12h13M8 18h13M3.5 6h.01M3.5 12h.01M3.5 18h.01"/>',
  timeline: '<path d="M4 6h9M8 12h10M12 18h8"/>',
  graph: '<circle cx="6" cy="12" r="2.5"/><circle cx="18" cy="6" r="2.5"/><circle cx="18" cy="18" r="2.5"/><path d="m8.3 10.9 7.4-3.8M8.3 13.1l7.4 3.8"/>',
  link: '<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1"/><path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/>',
  chevl: '<path d="m15 6-6 6 6 6"/>',
  // The sidebar's Spend, as the mock draws it.
  dollar: '<path d="M12 3v18"/><path d="M16.5 7.5c0-1.7-2-3-4.5-3s-4.5 1.3-4.5 3.2c0 4.3 9 2.3 9 6.6 0 1.9-2 3.2-4.5 3.2s-4.5-1.3-4.5-3"/>',
  trace: '<circle cx="6" cy="5" r="2"/><circle cx="18" cy="12" r="2"/><circle cx="18" cy="19" r="2"/><path d="M6 7v8a4 4 0 0 0 4 4h6M6 9a3 3 0 0 0 3 3h7"/>',
  // A connection, code, JSON, a pointer, what a key may do, the way back, sending to a channel, a channel, the
  // web, and pause and play.
  plug: '<path d="M9 3v5M15 3v5"/><path d="M6 8h12v3a6 6 0 0 1-12 0z"/><path d="M12 17v4"/>',
  code: '<path d="m8 7-5 5 5 5M16 7l5 5-5 5"/>',
  braces: '<path d="M8 4H7a2 2 0 0 0-2 2v4a2 2 0 0 1-2 2 2 2 0 0 1 2 2v4a2 2 0 0 0 2 2h1M16 4h1a2 2 0 0 1 2 2v4a2 2 0 0 0 2 2 2 2 0 0 0-2 2v4a2 2 0 0 1-2 2h-1"/>',
  cursor: '<path d="m5 4 14 6-6 2-2 6z"/>',
  shield: '<path d="M12 3 4 6v6c0 4.5 3.2 7.7 8 9 4.8-1.3 8-4.5 8-9V6z"/>',
  arrowl: '<path d="M19 12H5M11 6l-6 6 6 6"/>',
  send: '<path d="M21 3 10 14"/><path d="M21 3 14.5 21l-4.5-7-7-4.5z"/>',
  hash: '<path d="M5 9h14M5 15h14M10 4 8 20M16 4l-2 16"/>',
  globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/>',
  pause: '<path d="M8.5 5v14M15.5 5v14"/>',
  play: '<path d="M7 4v16l13-8z"/>',
  // What a person changed by hand: the mark of a change in the history, an Edit button.
  pencil: '<path d="M4 20h4L19.5 8.5a2.1 2.1 0 0 0-3-3L5 17z"/><path d="m14.5 7.5 3 3"/>',
  // A suite and an experiment, each an icon of its own. A suite is a list of checks: a check in a circle is how a
  // passed status looks. An experiment is a split, one half against the other: the flask is the Evals section's.
  suite: '<path d="m3 7 2 2 4-4"/><path d="M13 7h8"/><path d="m3 16 2 2 4-4"/><path d="M13 16h8"/>',
  experiment: '<path d="M8 19H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2h3"/><path d="M16 5h3a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-3"/><path d="M12 4v16"/>',
} as const;

export type IconName = keyof typeof ICONS;
