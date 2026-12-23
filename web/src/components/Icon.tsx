// The prototype's icon set, drawn on a 16-unit grid with a 1.5 stroke.

const paths = {
  home: <path d="M2.5 7 8 2.5 13.5 7v6a.5.5 0 0 1-.5.5H9.75v-4h-3.5v4H3a.5.5 0 0 1-.5-.5z" />,
  search: <><circle cx="7" cy="7" r="4.5" /><path d="m10.5 10.5 3 3" /></>,
  settings: <><path d="M2.5 5h5M11.5 5h2M2.5 11h2M8.5 11h5" /><circle cx="9.5" cy="5" r="1.75" /><circle cx="6.5" cy="11" r="1.75" /></>,
  keyboard: <><rect x="1.75" y="3.75" width="12.5" height="8.5" rx="1.5" /><path d="M4.5 6.5h.01M7 6.5h.01M9 6.5h.01M11.5 6.5h.01M5.5 9.5h5" /></>,
  theme: <><circle cx="8" cy="8" r="5.5" /><path d="M8 2.5a5.5 5.5 0 0 1 0 11z" fill="currentColor" /></>,
  panel: <><rect x="2" y="3" width="12" height="10" rx="2" /><path d="M6 3v10" /></>,
  more: <path d="M3.5 8h.01M8 8h.01M12.5 8h.01" strokeWidth="2.4" />,
  download: <path d="M8 2.5v8M4.5 7.5 8 11l3.5-3.5M2.5 13.5h11" />,
  upload: <path d="M8 10.5v-8M4.5 5.5 8 2l3.5 3.5M2.5 13.5h11" />,
  print: <><path d="M4.5 6V2.5h7V6M4.5 11.5h-2V6h11v5.5h-2" /><path d="M4.5 9.5h7v4h-7z" /></>,
  plus: <path d="M8 3v10M3 8h10" />,
  outline: <path d="M2.5 4h11M5 8h8.5M5 12h8.5" />,
  history: <><circle cx="8" cy="8" r="5.75" /><path d="M8 4.75V8l2.25 1.5" /></>,
  close: <path d="m3.5 3.5 9 9M12.5 3.5l-9 9" />,
  left: <path d="M10 3 5 8l5 5" />,
  right: <path d="m6 3 5 5-5 5" />,
  play: <path d="M5 3.5v9l7.5-4.5z" />,
  check: <path d="m3 8.5 3.25 3.25L13 4.5" />,
  file: <><path d="M4 2h5l3 3v8.5a.5.5 0 0 1-.5.5h-7a.5.5 0 0 1-.5-.5z" /><path d="M9 2v3h3" /></>,
  folder: <path d="M2 4.5a1 1 0 0 1 1-1h3L7.5 5H13a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1z" />,
  slides: <><rect x="2" y="3" width="12" height="8" rx="1.25" /><path d="M8 11v2.5M5.5 13.5h5" /></>,
  copy: <><rect x="5.5" y="5.5" width="8" height="8" rx="1.5" /><path d="M10.5 5.5v-2a1 1 0 0 0-1-1h-6a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2" /></>,
  trash: <path d="M3 4.5h10M6.5 4.5v-2h3v2M4.5 4.5l.5 9h6l.5-9" />,
  edit: <path d="M10.5 3 13 5.5 5.5 13H3v-2.5z" />,
  chat: <path d="M2.5 4a1 1 0 0 1 1-1h9a1 1 0 0 1 1 1v6.5a1 1 0 0 1-1 1H7.5l-3 2.5v-2.5h-1a1 1 0 0 1-1-1z" />,
  skill: <path d="M8 2.5 9.4 6.6 13.5 8 9.4 9.4 8 13.5 6.6 9.4 2.5 8l4.1-1.4z" />,
  // Extensions of the set for file kinds the prototype does not show.
  image: <><rect x="2" y="3" width="12" height="10" rx="1.5" /><circle cx="5.75" cy="6.25" r="1.1" /><path d="m2.5 12 3.5-3.5 2.5 2.5 2-2 3 3" /></>,
  code: <path d="M6 4.5 2.5 8 6 11.5M10 4.5 13.5 8 10 11.5" />,
  web: <><circle cx="8" cy="8" r="5.75" /><path d="M2.25 8h11.5M8 2.25c1.6 1.6 2.4 3.5 2.4 5.75S9.6 12.15 8 13.75C6.4 12.15 5.6 10.25 5.6 8S6.4 3.85 8 2.25z" /></>,
  restore: <path d="M3.5 6.5h6.25a3.25 3.25 0 0 1 0 6.5H6M6 3.5l-3 3 3 3" />,
  external: <path d="M9 2.5h4.5V7M13.5 2.5 7.5 8.5M11.5 9.5v3a1 1 0 0 1-1 1h-7a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1h3" />,
  pin: <path d="M5.5 2.5h5M6.5 2.5v3.75L4.5 9.5h7l-2-3.25V2.5M8 9.5v4" />,
  split: <><rect x="2" y="3" width="12" height="10" rx="2" /><path d="M8 3v10" /></>,
  alert: <><path d="M8 2.25 14 13H2z" /><path d="M8 6.5v3M8 11.25h.01" /></>,
};

export type IconName = keyof typeof paths;

export function Icon({ name }: { name: IconName }) {
  return (
    <svg className="i" viewBox="0 0 16 16" aria-hidden="true">
      {paths[name]}
    </svg>
  );
}

export function kindIcon(kind: string): IconName {
  switch (kind) {
    case "folder": return "folder";
    case "pdf": return "slides";
    case "image":
    case "svg": return "image";
    case "html": return "web";
    case "text": return "code";
    default: return "file";
  }
}
