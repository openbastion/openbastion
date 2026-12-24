import {
  forwardRef,
  useEffect,
  useId,
  useRef,
  type ButtonHTMLAttributes,
  type HTMLAttributes,
  type InputHTMLAttributes,
  type LabelHTMLAttributes,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
} from "react";
import { AlertTriangle, Check, Close, Info } from "./icons";

export function cx(...parts: Array<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(" ");
}

/* ---------- Bouton ---------- */
type ButtonVariant = "default" | "primary" | "ghost" | "danger" | "subtle";
type ButtonSize = "sm" | "md" | "icon";

export const Button = forwardRef<
  HTMLButtonElement,
  ButtonHTMLAttributes<HTMLButtonElement> & { variant?: ButtonVariant; size?: ButtonSize; block?: boolean }
>(function Button({ variant = "default", size = "md", block, className, type = "button", ...props }, ref) {
  return (
    <button
      ref={ref}
      type={type}
      className={cx(
        "btn",
        variant !== "default" && `btn--${variant}`,
        size !== "md" && `btn--${size}`,
        block && "btn--block",
        className,
      )}
      {...props}
    />
  );
});

/* ---------- Badge ---------- */
type BadgeTone = "neutral" | "ok" | "warn" | "danger" | "info" | "accent";

export function Badge({
  tone = "neutral",
  dot,
  pulse,
  children,
  className,
}: {
  tone?: BadgeTone;
  dot?: boolean;
  pulse?: boolean;
  children: ReactNode;
  className?: string;
}) {
  return (
    <span className={cx("badge", tone !== "neutral" && `badge--${tone}`, className)}>
      {dot ? <span className={cx("badge__dot", pulse && "pulse-dot")} aria-hidden="true" /> : null}
      {children}
    </span>
  );
}

/* ---------- Encart ---------- */
type CalloutTone = "info" | "success" | "warning" | "danger";

export function Callout({
  tone = "info",
  children,
  className,
  role,
}: {
  tone?: CalloutTone;
  children: ReactNode;
  className?: string;
  role?: string;
}) {
  const Icon = tone === "success" ? Check : tone === "warning" || tone === "danger" ? AlertTriangle : Info;
  return (
    <div className={cx("callout", tone !== "info" && `callout--${tone}`, className)} role={role}>
      <span className="callout__icon">
        <Icon size={17} />
      </span>
      <div className="min-w-0">{children}</div>
    </div>
  );
}

/* ---------- Champs ---------- */
export function Label({ className, ...props }: LabelHTMLAttributes<HTMLLabelElement>) {
  return <label className={cx("label", className)} {...props} />;
}

export const Input = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement>>(function Input(
  { className, ...props },
  ref,
) {
  return <input ref={ref} className={cx("input", className)} {...props} />;
});

export const Select = forwardRef<HTMLSelectElement, SelectHTMLAttributes<HTMLSelectElement>>(function Select(
  { className, ...props },
  ref,
) {
  return <select ref={ref} className={cx("select", className)} {...props} />;
});

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaHTMLAttributes<HTMLTextAreaElement>>(function Textarea(
  { className, ...props },
  ref,
) {
  return <textarea ref={ref} className={cx("textarea", className)} {...props} />;
});

export const Switch = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement>>(function Switch(
  { className, type = "checkbox", ...props },
  ref,
) {
  return <input ref={ref} type={type} className={cx("switch", className)} {...props} />;
});

/* ---------- Surfaces ---------- */
export function Surface({
  flush,
  tint,
  className,
  children,
  title,
  sub,
  actions,
  ...props
}: Omit<HTMLAttributes<HTMLElement>, "title"> & {
  flush?: boolean;
  tint?: boolean;
  title?: ReactNode;
  sub?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <section className={cx("surface", flush && "surface--flush", tint && "surface--tint", className)} {...props}>
      {title || actions ? (
        <div className="surface__head">
          <div className="min-w-0">
            {title ? <h2 className="surface__title">{title}</h2> : null}
            {sub ? <p className="surface__sub">{sub}</p> : null}
          </div>
          {actions ? <div className="row">{actions}</div> : null}
        </div>
      ) : null}
      {children}
    </section>
  );
}

export function EmptyState({ children }: { children: ReactNode }) {
  return <div className="empty">{children}</div>;
}

/* ---------- Onglets ---------- */
export interface TabItem {
  id: string;
  label: string;
}

export function TabList({
  label,
  items,
  value,
  onChange,
}: {
  label: string;
  items: TabItem[];
  value: string;
  onChange: (id: string) => void;
}) {
  const refs = useRef<Array<HTMLButtonElement | null>>([]);

  function focusTab(index: number) {
    const next = (index + items.length) % items.length;
    onChange(items[next].id);
    refs.current[next]?.focus();
  }

  return (
    <div className="tabs__list" role="tablist" aria-label={label}>
      {items.map((item, index) => {
        const selected = item.id === value;
        return (
          <button
            key={item.id}
            ref={(node) => {
              refs.current[index] = node;
            }}
            type="button"
            role="tab"
            id={`tab-${item.id}`}
            aria-selected={selected}
            aria-controls={`panel-${item.id}`}
            tabIndex={selected ? 0 : -1}
            className="tabs__trigger"
            onClick={() => onChange(item.id)}
            onKeyDown={(event) => {
              if (event.key === "ArrowRight") {
                event.preventDefault();
                focusTab(index + 1);
              } else if (event.key === "ArrowLeft") {
                event.preventDefault();
                focusTab(index - 1);
              } else if (event.key === "Home") {
                event.preventDefault();
                focusTab(0);
              } else if (event.key === "End") {
                event.preventDefault();
                focusTab(items.length - 1);
              }
            }}
          >
            {item.label}
          </button>
        );
      })}
    </div>
  );
}

/* ---------- Progression ---------- */
export function Progress({ value, max = 100, label }: { value: number; max?: number; label: string }) {
  const pct = Math.max(0, Math.min(100, (value / max) * 100));
  return (
    <div
      className="progress"
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={max}
      aria-valuenow={Math.round(value)}
    >
      <div className="progress__fill" style={{ width: `${pct}%` }} />
    </div>
  );
}

/* ---------- Dialogue natif (modale, tiroir, alerte) ---------- */
export function Modal({
  open,
  onClose,
  title,
  description,
  children,
  footer,
  variant = "dialog",
  alert,
  titleClassName,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  description?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  variant?: "dialog" | "sheet" | "narrow";
  alert?: boolean;
  titleClassName?: string;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const descId = useId();

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    if (open && !dialog.open) {
      dialog.showModal();
      const previous = document.documentElement.style.overflow;
      document.documentElement.style.overflow = "hidden";
      return () => {
        document.documentElement.style.overflow = previous;
      };
    }
    if (!open && dialog.open) dialog.close();
  }, [open]);

  return (
    <dialog
      ref={ref}
      className={cx("modal", variant === "sheet" && "modal--sheet", variant === "narrow" && "modal--narrow")}
      role={alert ? "alertdialog" : undefined}
      aria-labelledby={titleId}
      aria-describedby={description ? descId : undefined}
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
      onClose={(event) => {
        // Un dialogue imbriqué (confirmation dans un tiroir) émet son propre `close` : React le fait
        // remonter jusqu'ici, d'où le test sur la cible pour ne fermer que ce dialogue-ci.
        if (event.target === ref.current && open) onClose();
      }}
      onClick={(event) => {
        if (event.target === ref.current) onClose();
      }}
    >
      <div className="modal__head">
        <div className="min-w-0">
          <h2 className={cx("modal__title", titleClassName)} id={titleId}>
            {title}
          </h2>
          {description ? (
            <div className="modal__desc" id={descId}>
              {description}
            </div>
          ) : null}
        </div>
        <Button variant="ghost" size="icon" aria-label="Fermer" onClick={onClose}>
          <Close size={16} />
        </Button>
      </div>
      <div className="modal__body">{children}</div>
      {footer ? <div className="modal__foot">{footer}</div> : null}
    </dialog>
  );
}
