import { cloneElement, forwardRef, isValidElement, type FormHTMLAttributes, type HTMLAttributes, type ReactElement, type ReactNode } from "react";
import { cn } from "../lib/cn";
import { Label } from "./Label";

// Tailwind utilities on the design tokens (ADR-0166).
const form = "grid gap-4 min-w-0";
const field = "grid [align-content:start] gap-2 min-w-0";
const labelRow = "flex items-baseline gap-[.2rem]";
const fieldLabel = "text-fg-secondary text-[0.84rem] font-[600]";
const requiredMarker = "text-danger text-[.9em] leading-[1]";
const fieldDescription = "m-0 text-fg-tertiary text-[0.8rem] leading-[1.45]";
const fieldError = "text-danger text-[0.8rem] leading-[1.4]";
const description = "m-0 text-fg-tertiary text-[0.8rem] leading-[1.45]";

export type FormProps = FormHTMLAttributes<HTMLFormElement>;
export const Form = forwardRef<HTMLFormElement, FormProps>(function Form({ className, ...props }, ref) {
  return <form {...props} ref={ref} data-slot="form" className={cn(form, className)} />;
});
Form.displayName = "Form";

export type FormFieldProps = {
  id: string;
  label: ReactNode;
  description?: ReactNode;
  error?: ReactNode;
  required?: boolean;
  className?: string;
  children: ReactNode;
};
export function FormField({ id, label, description, error, required = false, className, children }: FormFieldProps) {
  const descriptionId = description ? `${id}-description` : undefined;
  const errorId = error ? `${id}-error` : undefined;
  return (
    <div data-slot="form-field" className={cn(field, className)}>
      <div className={labelRow}>
        <Label className={fieldLabel} htmlFor={id}>{label}</Label>
        {required ? <span className={requiredMarker} aria-hidden="true">*</span> : null}
      </div>
      {isValidElement(children)
        ? cloneElement(children as ReactElement<Record<string, unknown>>, {
            id,
            "aria-describedby": [descriptionId, errorId].filter(Boolean).join(" ") || undefined,
            "aria-invalid": error ? true : undefined,
            required,
          })
        : children}
      {description ? <div className={fieldDescription} id={descriptionId}>{description}</div> : null}
      {error ? <div className={fieldError} id={errorId} role="alert">{error}</div> : null}
    </div>
  );
}

export type FormDescriptionProps = HTMLAttributes<HTMLParagraphElement>;
export function FormDescription({ className, ...props }: FormDescriptionProps) {
  return <p {...props} className={cn(description, className)} />;
}
