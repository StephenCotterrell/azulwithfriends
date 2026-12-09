import { useEffect, useRef, useState, type ComponentProps } from "react";
import { Ceramic } from "./Ceramic";
import { GuestPanel } from "./GuestPanel";
import { HomeScreenApp } from "./HomeScreenApp";
import { ThemeToggle } from "./ThemeToggle";

export function PlayerMenu({ appDisabled, ...props }: ComponentProps<typeof GuestPanel> & { appDisabled: boolean }) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    function dismiss(event: PointerEvent | FocusEvent) {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(false);
    }
    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("focusin", dismiss);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("focusin", dismiss);
    };
  }, [open]);

  return <div className="player-menu" ref={root} onKeyDown={event => {
    if (open && event.key === "Escape") {
      event.preventDefault();
      setOpen(false);
      trigger.current?.focus();
    }
  }}>
    <button className="player-menu-trigger" ref={trigger} aria-label="Player menu"
      aria-expanded={open} aria-controls="player-settings" onClick={() => setOpen(!open)}>
      <Ceramic color="blue" /><span aria-hidden="true" className="player-chevron" />
    </button>
    <section id="player-settings" aria-label="Player settings" hidden={!open}>
      {open && <GuestPanel {...props} />}
      <ThemeToggle appearance />
      {open && <HomeScreenApp disabled={appDisabled} />}
    </section>
  </div>;
}
