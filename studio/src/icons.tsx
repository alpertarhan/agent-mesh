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
export const IconPause = () => (
	<svg {...base}>
		<path d="M5.5 3.5v9M10.5 3.5v9" />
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
export const IconSearch = () => (
	<svg {...base}>
		<circle cx="7" cy="7" r="4.25" />
		<path d="M10.2 10.2 13.5 13.5" />
	</svg>
);
export const IconChevron = ({ down }: { down: boolean }) => (
	<svg {...base} style={{ transform: down ? "rotate(180deg)" : undefined }}>
		<path d="M3.5 10 8 5.5 12.5 10" />
	</svg>
);
