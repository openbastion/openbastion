import type { ReactNode, SVGProps } from "react";

type IconProps = SVGProps<SVGSVGElement> & { size?: number };

function Svg({ size = 16, children, ...props }: IconProps & { children: ReactNode }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      {...props}
    >
      {children}
    </svg>
  );
}

export const Menu = (p: IconProps) => (
  <Svg {...p}><path d="M4 7h16M4 12h16M4 17h10" /></Svg>
);

export const Close = (p: IconProps) => (
  <Svg {...p}><path d="M6 6l12 12M18 6L6 18" /></Svg>
);

export const Sun = (p: IconProps) => (
  <Svg {...p}><circle cx="12" cy="12" r="4" /><path d="M12 2.5v2M12 19.5v2M4.6 4.6l1.4 1.4M18 18l1.4 1.4M2.5 12h2M19.5 12h2M4.6 19.4L6 18M18 6l1.4-1.4" /></Svg>
);

export const Moon = (p: IconProps) => (
  <Svg {...p}><path d="M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z" /></Svg>
);

export const ChevronLeft = (p: IconProps) => (
  <Svg {...p}><path d="M14.5 5.5 8 12l6.5 6.5" /></Svg>
);

export const ChevronRight = (p: IconProps) => (
  <Svg {...p}><path d="M9.5 5.5 16 12l-6.5 6.5" /></Svg>
);

export const ArrowLeft = (p: IconProps) => (
  <Svg {...p}><path d="M19 12H5M11 6l-6 6 6 6" /></Svg>
);

export const ArrowRight = (p: IconProps) => (
  <Svg {...p}><path d="M5 12h14M13 6l6 6-6 6" /></Svg>
);

export const Search = (p: IconProps) => (
  <Svg {...p}><circle cx="11" cy="11" r="6.5" /><path d="m16 16 4.5 4.5" /></Svg>
);

export const Shield = (p: IconProps) => (
  <Svg {...p}><path d="M12 3 19.5 6v6.2c0 4.3-3.2 7.2-7.5 8.8-4.3-1.6-7.5-4.5-7.5-8.8V6z" /><path d="M12 9v6M9.5 11.5h5" /></Svg>
);

export const Monitor = (p: IconProps) => (
  <Svg {...p}><rect x="3" y="4.5" width="18" height="12" rx="2" /><path d="M8.5 20h7M12 16.5V20" /></Svg>
);

export const Copy = (p: IconProps) => (
  <Svg {...p}><rect x="9" y="9" width="11" height="11" rx="2" /><path d="M5 15V6a2 2 0 0 1 2-2h9" /></Svg>
);

export const FileTransfer = (p: IconProps) => (
  <Svg {...p}><path d="M7 3.5h7l4 4V20.5H7z" /><path d="M14 3.5v4h4M10 13h5M10 16.5h3" /></Svg>
);

export const Play = (p: IconProps) => (
  <Svg {...p}><path d="M7.5 5.5v13l11-6.5z" fill="currentColor" stroke="none" /></Svg>
);

export const Pause = (p: IconProps) => (
  <Svg {...p}><path d="M7.5 5.5h3v13h-3zM13.5 5.5h3v13h-3z" fill="currentColor" stroke="none" /></Svg>
);

export const Key = (p: IconProps) => (
  <Svg {...p}><circle cx="8" cy="15" r="4" /><path d="m11 12 8-8M16 7l2.5 2.5M13.5 9.5 16 12" /></Svg>
);

export const Check = (p: IconProps) => (
  <Svg {...p}><path d="m5 12.5 4.5 4.5L19 7.5" /></Svg>
);

export const AlertTriangle = (p: IconProps) => (
  <Svg {...p}><path d="M12 4 21 19.5H3z" /><path d="M12 10v4.5M12 17.2v.1" /></Svg>
);

export const Info = (p: IconProps) => (
  <Svg {...p}><circle cx="12" cy="12" r="8.5" /><path d="M12 11v5M12 7.8v.1" /></Svg>
);

export const Pin = (p: IconProps) => (
  <Svg {...p}><path d="M9 4h6l-1 5 3 3v2H7v-2l3-3z" /><path d="M12 14v6" /></Svg>
);

export const Eye = (p: IconProps) => (
  <Svg {...p}><path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z" /><circle cx="12" cy="12" r="3" /></Svg>
);

export const Refresh = (p: IconProps) => (
  <Svg {...p}><path d="M20 11a8 8 0 0 0-14.5-4M4 4v4h4M4 13a8 8 0 0 0 14.5 4M20 20v-4h-4" /></Svg>
);

export const Lock = (p: IconProps) => (
  <Svg {...p}><rect x="5" y="10.5" width="14" height="9.5" rx="2" /><path d="M8 10.5V8a4 4 0 0 1 8 0v2.5" /></Svg>
);

export const Spark = (p: IconProps) => (
  <Svg {...p}><path d="M12 3.5 13.8 9l5.5 1.8-5.5 1.8L12 18.2l-1.8-5.6L4.7 10.8 10.2 9z" /></Svg>
);

export const Dashboard = (p: IconProps) => (
  <Svg {...p}><rect x="4" y="4" width="7" height="7" rx="1.5" /><rect x="13" y="4" width="7" height="7" rx="1.5" /><rect x="4" y="13" width="7" height="7" rx="1.5" /><rect x="13" y="13" width="7" height="7" rx="1.5" /></Svg>
);

export const Database = (p: IconProps) => (
  <Svg {...p}><ellipse cx="12" cy="6" rx="7" ry="2.8" /><path d="M5 6v6c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8V6M5 12v6c0 1.5 3.1 2.8 7 2.8s7-1.3 7-2.8v-6" /></Svg>
);

export const Users = (p: IconProps) => (
  <Svg {...p}><circle cx="9" cy="8.5" r="3.2" /><path d="M3.5 19.5c0-3 2.5-5 5.5-5s5.5 2 5.5 5" /><circle cx="17" cy="9.5" r="2.4" /><path d="M16 14.7c2.3.2 4.3 1.8 4.5 4.8" /></Svg>
);

export const Sliders = (p: IconProps) => (
  <Svg {...p}><path d="M4 7h10M18 7h2M4 12h4M12 12h8M4 17h12M20 17h0" /><circle cx="16" cy="7" r="2" /><circle cx="10" cy="12" r="2" /><circle cx="18" cy="17" r="2" /></Svg>
);

export const List = (p: IconProps) => (
  <Svg {...p}><rect x="4.5" y="3.5" width="15" height="17" rx="2" /><path d="M8 8.5h8M8 12h8M8 15.5h5" /></Svg>
);

export const Home = (p: IconProps) => (
  <Svg {...p}><path d="M4 11 12 4l8 7" /><path d="M6 9.8V19.5h12V9.8M10 19.5v-5h4v5" /></Svg>
);

export const User = (p: IconProps) => (
  <Svg {...p}><circle cx="12" cy="8.5" r="3.5" /><path d="M5 19.5c0-3.4 3.1-5.5 7-5.5s7 2.1 7 5.5" /></Svg>
);

export const Terminal = (p: IconProps) => (
  <Svg {...p}><rect x="3.5" y="4.5" width="17" height="15" rx="2" /><path d="m7.5 9.5 3 2.5-3 2.5M12.5 15h4" /></Svg>
);

export const Logo = (p: IconProps) => (
  <Svg {...p}><path d="M12 3 20 7.3v6.5c0 4.5-3.4 7.6-8 9.2-4.6-1.6-8-4.7-8-9.2V7.3z" /><path d="M12 8v7M9 11h6" /></Svg>
);
