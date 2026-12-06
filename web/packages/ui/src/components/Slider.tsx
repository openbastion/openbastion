import { forwardRef, type InputHTMLAttributes } from "react";
import { cn } from "../lib/cn";
import { Input } from "./Input";

// Tailwind utilities on the design tokens (ADR-0166), after those of Input: of two that set the
// same property, this component's win, as its rules followed .ob-input in the cascade.
const own = "focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] disabled:opacity-[0.55] disabled:cursor-not-allowed block w-full min-h-[2rem] [accent-color:var(--ob-color-accent)] cursor-pointer forced-colors:[accent-color:Highlight]";

export type SliderProps = Omit<InputHTMLAttributes<HTMLInputElement>, "type">;
export const Slider = forwardRef<HTMLInputElement, SliderProps>(function Slider({ className, min = 0, max = 100, step = 1, ...props }, ref) {
  return <Input {...props} ref={ref} type="range" min={min} max={max} step={step} className={cn(own, className)} />;
});
Slider.displayName = "Slider";
