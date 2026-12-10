import "./globals.css";
import { VisitTracker } from "@/components/visit-tracker";
import type { Metadata } from "next";
import { GeistSans } from "geist/font/sans";
import { GeistMono } from "geist/font/mono";
import { Fraunces, IBM_Plex_Mono } from "next/font/google";

// Display serif for headlines and a typewriter mono for labels (globals.css
// --font-display / --font-typewriter).
const fraunces = Fraunces({ subsets: ["latin"], variable: "--font-fraunces", axes: ["opsz"], display: "swap" });
const plexMono = IBM_Plex_Mono({ subsets: ["latin"], weight: ["400", "500"], variable: "--font-plex-mono", display: "swap" });

export const metadata: Metadata = {
  title: "Apex: prompts in, durable workflows out",
  description:
    "Apex compiles a plain-English request into a validated workflow graph over 6,758 real integration actions, then runs it durably on Temporal.",
  metadataBase: new URL(process.env.SITE_URL || "http://localhost:3000"),
};

// Runs before paint so the page never flashes the wrong mode. Light is the
// default; dark only when the visitor chose it with the toggle. Kept as a tiny
// string so it can be inlined in <head>.
const themeInit = `(function(){try{if(localStorage.getItem('theme')==='dark')document.documentElement.classList.add('dark');}catch(e){}})();`;

export default function RootLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <html
      lang="en"
      className={`${GeistSans.variable} ${GeistMono.variable} ${fraunces.variable} ${plexMono.variable}`}
      suppressHydrationWarning
    >
      <head>
        <script dangerouslySetInnerHTML={{ __html: themeInit }} />
      </head>
      <body className="min-h-screen antialiased"><VisitTracker />{children}</body>
    </html>
  );
}
