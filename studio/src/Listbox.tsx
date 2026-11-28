import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

export type Option = { value: string; label: ReactNode; count?: number };

/** A real listbox: a button that opens a popup list, with arrow keys, Home, End, Enter and Escape. */
export function Listbox({ label, value, options, onChange }: { label: string; value: string; options: Option[]; onChange: (v: string) => void }) {
	const id = useId();
	const button = useRef<HTMLButtonElement>(null);
	const list = useRef<HTMLUListElement>(null);
	const [open, setOpen] = useState(false);
	const [active, setActive] = useState(0);
	const [at, setAt] = useState({ left: 0, top: 0 });
	const chosen = Math.max(0, options.findIndex((o) => o.value === value));
	const show = () => {
		const r = button.current!.getBoundingClientRect();
		setAt({ left: r.left, top: r.bottom + 6 });
		setActive(chosen);
		setOpen(true);
	};
	const close = (back = true) => {
		setOpen(false);
		if (back) button.current?.focus();
	};
	const pick = (i: number) => {
		onChange(options[i]!.value);
		close();
	};
	useEffect(() => {
		if (!open) return;
		list.current?.focus();
		const away = (e: Event) => {
			if (!list.current?.contains(e.target as Node) && !button.current?.contains(e.target as Node)) close(false);
		};
		document.addEventListener("pointerdown", away, true);
		return () => document.removeEventListener("pointerdown", away, true);
	}, [open]);
	const onList = (e: KeyboardEvent) => {
		const last = options.length - 1;
		const to = e.key === "ArrowDown" ? Math.min(last, active + 1) : e.key === "ArrowUp" ? Math.max(0, active - 1) : e.key === "Home" ? 0 : e.key === "End" ? last : -1;
		if (to >= 0) {
			e.preventDefault();
			setActive(to);
		} else if (e.key === "Enter" || e.key === " ") {
			e.preventDefault();
			pick(active);
		} else if (e.key === "Escape") {
			// Only the popup closes: the tray behind it stays.
			e.preventDefault();
			e.nativeEvent.stopPropagation();
			close();
		} else if (e.key === "Tab") close(false);
	};
	return (
		<div className="pick">
			<button
				ref={button}
				type="button"
				aria-label={label}
				aria-haspopup="listbox"
				aria-expanded={open}
				aria-controls={open ? id : undefined}
				onClick={() => (open ? close() : show())}
				onKeyDown={(e) => {
					if (!open && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
						e.preventDefault();
						show();
					}
				}}
			>
				{options[chosen]!.label}
			</button>
			{open && (
				<ul
					ref={list}
					id={id}
					role="listbox"
					aria-label={label}
					tabIndex={-1}
					aria-activedescendant={id + "-" + active}
					className="pick-pop"
					style={at}
					onKeyDown={onList}
				>
					{options.map((o, i) => (
						<li
							key={o.value}
							id={id + "-" + i}
							role="option"
							aria-selected={i === chosen}
							data-active={i === active || undefined}
							onPointerMove={() => setActive(i)}
							onClick={() => pick(i)}
						>
							{o.label}
							{o.count !== undefined && <span className="n">{o.count}</span>}
						</li>
					))}
				</ul>
			)}
		</div>
	);
}
