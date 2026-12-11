import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

const css = readFileSync(new URL('./styles.css', import.meta.url), 'utf8');

function declaredColor(blockStart: RegExp): string {
  const match = css.match(blockStart);
  if (!match) throw new Error(`missing CSS declaration: ${blockStart}`);
  return match[1].toLowerCase();
}

function luminance(hex: string): number {
  const channels = [1, 3, 5].map((index) =>
    parseInt(hex.slice(index, index + 2), 16),
  );
  const linear = channels.map((value) => {
    const srgb = value / 255;
    return srgb <= 0.04045 ? srgb / 12.92 : ((srgb + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2];
}

function contrast(foreground: string, background: string): number {
  const [light, dark] = [luminance(foreground), luminance(background)].sort(
    (a, b) => b - a,
  );
  return (light + 0.05) / (dark + 0.05);
}

describe('WCAG 2.1 AA stylesheet contrast', () => {
  it('footer text meets 4.5:1 against the page background (SC 1.4.3)', () => {
    const foreground = declaredColor(
      /footer\s*\{[^}]*color:\s*(#[0-9a-f]{6})/i,
    );
    expect(contrast(foreground, '#f4f6fa')).toBeGreaterThanOrEqual(4.5);
  });

  it('input and button borders meet 3:1 against white (SC 1.4.11)', () => {
    const inputBorder = declaredColor(
      /\ninput\s*\{[^}]*border:\s*1px solid\s*(#[0-9a-f]{6})/i,
    );
    const buttonBorder = declaredColor(
      /\nbutton\s*\{[^}]*border:\s*1px solid\s*(#[0-9a-f]{6})/i,
    );
    expect(contrast(inputBorder, '#ffffff')).toBeGreaterThanOrEqual(3);
    expect(contrast(buttonBorder, '#ffffff')).toBeGreaterThanOrEqual(3);
  });
});
