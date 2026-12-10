import { forwardRef, type InputHTMLAttributes } from "react";
import { cn } from "../lib/cn";
import { calendarClass } from "../lib/content-classes";

export type CalendarProps = Omit<InputHTMLAttributes<HTMLInputElement>, "type">;
export const Calendar = forwardRef<HTMLInputElement, CalendarProps>(function Calendar({ className, ...props }, ref) { return <input {...props} ref={ref} type="date" data-slot="calendar" className={cn(calendarClass, className)} />; });
Calendar.displayName = "Calendar";
