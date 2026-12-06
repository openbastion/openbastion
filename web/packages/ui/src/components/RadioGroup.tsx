import { createContext, forwardRef, useContext, useId, useState, type FieldsetHTMLAttributes, type InputHTMLAttributes, type ReactNode } from "react";
import { cn } from "../lib/cn";
import { Input } from "./Input";
import { Label } from "./Label";

// Tailwind utilities on the design tokens (ADR-0166).
const group = "flex flex-col gap-2 min-w-0 m-0 p-0 border-0";
const orientations = { horizontal: "flex-row flex-wrap gap-x-4", vertical: "" } as const;
const legend = "mb-1 text-fg-secondary text-[0.84rem] font-[600]";
const item = "inline-flex items-center gap-2 min-h-[2rem] text-fg text-[0.88rem] cursor-pointer [&:has(input:disabled)]:opacity-[0.55] [&:has(input:disabled)]:cursor-not-allowed";
const control = "focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] w-[1rem] h-[1rem] m-0 [accent-color:var(--ob-color-accent)] forced-colors:[border-color:CanvasText]";

type RadioGroupContextValue = {
  name: string;
  value: string | undefined;
  disabled: boolean;
  select: (value: string) => void;
};
const RadioGroupContext = createContext<RadioGroupContextValue | null>(null);

export type RadioGroupProps = Omit<FieldsetHTMLAttributes<HTMLFieldSetElement>, "onChange"> & {
  name?: string;
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  disabled?: boolean;
  label?: ReactNode;
  orientation?: "horizontal" | "vertical";
};
export function RadioGroup({ name, value, defaultValue, onValueChange, disabled = false, label, orientation = "vertical", className, children, ...props }: RadioGroupProps) {
  const generatedName = useId();
  const [internalValue, setInternalValue] = useState(defaultValue);
  const selected = value === undefined ? internalValue : value;
  const select = (next: string) => {
    if (disabled) return;
    if (value === undefined) setInternalValue(next);
    onValueChange?.(next);
  };
  return (
    <RadioGroupContext.Provider value={{ name: name ?? generatedName, value: selected, disabled, select }}>
      <fieldset {...props} disabled={disabled} data-slot="radio-group" data-orientation={orientation} className={cn(group, orientations[orientation], className)}>
        {label ? <legend className={legend}>{label}</legend> : null}
        {children}
      </fieldset>
    </RadioGroupContext.Provider>
  );
}

export type RadioGroupItemProps = Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "name" | "value" | "checked" | "defaultChecked" | "onChange"> & {
  value: string;
  label: ReactNode;
};
export const RadioGroupItem = forwardRef<HTMLInputElement, RadioGroupItemProps>(function RadioGroupItem({ value, label, id, className, ...props }, ref) {
  const context = useContext(RadioGroupContext);
  if (!context) throw new Error("RadioGroupItem doit être utilisé dans RadioGroup.");
  const generatedId = useId();
  const inputId = id ?? generatedId;
  return (
    <Label className={cn(item, className)} htmlFor={inputId}>
      <Input {...props} ref={ref} id={inputId} type="radio" name={context.name} value={value} checked={context.value === value} disabled={context.disabled || props.disabled} onChange={() => context.select(value)} className={control} />
      <span>{label}</span>
    </Label>
  );
});
RadioGroupItem.displayName = "RadioGroupItem";
