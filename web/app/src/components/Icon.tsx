// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The few line icons of the frame, drawn here so nothing loads from elsewhere (ADR-0014).
const paths = {
  overview: "M3 12h4l3-8 4 16 3-8h4",
  incidents: "M6 8a6 6 0 1 1 12 0c0 7 3 9 3 9H3s3-2 3-9M10.3 21a1.9 1.9 0 0 0 3.4 0",
  hosts: "M3 4h18v7H3zM3 13h18v7H3zM7 7.5h.01M7 16.5h.01",
  availability: "M4 20V10M10 20V4M16 20v-7M22 20H2",
  insights: "M3 20h18M5 16l4-5 3 3 4-6 3 3M17 5h3v3",
  charts: "M3 17l5-6 4 3 4-7 5 5M3 21h18",
  panels: "M3 4h18v12H3zM8 20h8",
  settings: "M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M16 4v4M10 10v4M18 16v4",
  search: "M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM20 20l-4-4",
  explore: "M4 6l6-2 4 2 6-2v14l-6 2-4-2-6 2zM10 4v14M14 6v14",
  logout: "M15 4h4v16h-4M10 8l-4 4 4 4M6 12h10",
  arrow: "M5 12h14M13 6l6 6-6 6",
  map: "M9.5 3h5v5h-5zM12 8v4M5.5 12h13M5.5 12v4M18.5 12v4M3 16h5v5H3zM16 16h5v5h-5z",
  containers: "M12 3l8 4.5v9L12 21l-8-4.5v-9zM4 7.5l8 4.5 8-4.5M12 12v9",
  more: "M4 12h2M11 12h2M18 12h2",
  knowledge: "M4 5h6a2 2 0 0 1 2 2v12a2 2 0 0 0-2-2H4zM20 5h-6a2 2 0 0 0-2 2v12a2 2 0 0 1 2-2h6z",
  check: "M5 12l4 4 10-10",
  thumbUp: "M3 11h4v9H3zM7 11l4-8h1a2 2 0 0 1 2 2v4h5a2 2 0 0 1 2 2l-1 7a2 2 0 0 1-2 2H7",
  agent: "M4 5h16v11H10l-5 4v-4H4z",
  thumbDown: "M3 13h4V4H3zM7 13l4 8h1a2 2 0 0 0 2-2v-4h5a2 2 0 0 0 2-2l-1-7a2 2 0 0 0-2-2H7",
} as const;

export type IconName = keyof typeof paths;

export function Icon({ name, size = 20 }: { name: IconName; size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.6}
      strokeLinecap="square"
      strokeLinejoin="miter"
      aria-hidden="true"
      focusable="false"
    >
      <path d={paths[name]} />
    </svg>
  );
}
