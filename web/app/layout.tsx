import type { Metadata } from "next";
import "./globals.css";
export const metadata: Metadata = {
  title: "Bodha — learn by doing",
  description: "A practical path to understanding.",
};
export default function RootLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}
