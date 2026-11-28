const base = {
	width: 16,
	height: 16,
	viewBox: "0 0 16 16",
	fill: "none",
	stroke: "currentColor",
	strokeWidth: 1.6,
	strokeLinecap: "round",
	strokeLinejoin: "round",
	"aria-hidden": true,
} as const;

export const Arrow = ({ className = "arrow" }: { className?: string }) => (
	<svg className={className} width="14" height="10" viewBox="0 0 14 10" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
		<path d="M1 5h11M8.5 1.5 12 5l-3.5 3.5" />
	</svg>
);
export const IconFit = () => (
	<svg {...base}>
		<path d="M2 6V3.5A1.5 1.5 0 0 1 3.5 2H6M10 2h2.5A1.5 1.5 0 0 1 14 3.5V6M14 10v2.5a1.5 1.5 0 0 1-1.5 1.5H10M6 14H3.5A1.5 1.5 0 0 1 2 12.5V10" />
	</svg>
);
export const IconArrange = () => (
	<svg {...base}>
		<rect x="6" y="6" width="4" height="4" rx="1" />
		<rect x="1.5" y="1.5" width="3" height="3" rx="0.8" />
		<rect x="11.5" y="1.5" width="3" height="3" rx="0.8" />
		<rect x="1.5" y="11.5" width="3" height="3" rx="0.8" />
		<rect x="11.5" y="11.5" width="3" height="3" rx="0.8" />
		<path d="M4.5 4.5 6 6M9.5 4.5l1 1M4.5 11.5 6 10M11.5 11.5 10 10" />
	</svg>
);
export const IconPause = () => (
	<svg {...base}>
		<path d="M5.5 3.5v9M10.5 3.5v9" />
	</svg>
);
export const IconPlay = () => (
	<svg {...base}>
		<path d="M5 3.5v9l7-4.5z" />
	</svg>
);
export const IconClose = () => (
	<svg {...base}>
		<path d="M4 4l8 8M12 4l-8 8" />
	</svg>
);
export const IconPower = () => (
	<svg {...base}>
		<path d="M8 2.5v5.5M4.2 4.6a5 5 0 1 0 7.6 0" />
	</svg>
);
export const IconChevron = ({ down }: { down: boolean }) => (
	<svg {...base} style={{ transform: down ? "rotate(180deg)" : undefined }}>
		<path d="M3.5 10 8 5.5 12.5 10" />
	</svg>
);
