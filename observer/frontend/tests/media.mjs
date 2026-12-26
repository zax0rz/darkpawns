// make media MEDIA_SCOPE=observer. Each image covers one specific control
// or result. All renders use a temporary library with synthetic data only.
import { writeFile } from "node:fs/promises";
import path from "node:path";

const shots = {
  first: {
    crop: ".connect",
    target: ".connect form > button.text",
    alt: "Check compatibility sits below Server address. Use the game's HTTP address and leave Observer token empty for this check.",
  },
  reading: {
    crop: ".transport",
    target: ".trace:not(.current) button",
    alt: "Wren has 5 of 21 HP. Select Rook or Hester on the same timeline to see that character's view.",
  },
  find: {
    crop: ".margin",
    target: ".results .hit",
    alt: "Find shows Wren's two command events for flee. Event 18 marks execution. Event 17 marks input.",
  },
};
export async function capture(page, name) {
  const dest = process.env.OBSERVER_MEDIA_OUT;
  const shot = shots[name];
  if (!dest || !shot) return;
  await page.evaluate(() => document.fonts.ready);
  await page.mouse.move(0, 0);
  const box = await page.locator(shot.crop).boundingBox();
  const target = await page.locator(shot.target).first().boundingBox();
  if (!target || !box) throw Error("Missing Observer media target " + name);
  await page.evaluate((p) => {
    const mask = document.createElement("div");
    mask.id = "capture-highlight";
    Object.assign(mask.style, {
      position: "fixed",
      pointerEvents: "none",
      zIndex: "1000",
      left: p.x - 5 + "px",
      top: p.y - 4 + "px",
      width: p.width + 10 + "px",
      height: p.height + 8 + "px",
      border: "2px solid #a8201a",
      boxShadow: "0 0 0 6000px rgb(26 22 20 / 14%)",
    });
    document.body.append(mask);
  }, target);
  try {
    const pad = name === "reading" ? 0 : 13;
    const { width, height } = page.viewportSize();
    const x = Math.max(0, Math.floor(box.x - pad)),
      y = Math.max(0, Math.floor(box.y - pad));
    const clip = {
      x,
      y,
      width: Math.min(width - x, Math.ceil(box.x + box.width + pad) - x),
      height: Math.min(height - y, Math.ceil(box.y + box.height + pad) - y),
    };
    if (name === "reading") clip.width = Math.min(690, clip.width);
    if (name === "find") {
      const last = await page.locator(".results .hit").last().boundingBox();
      clip.height = Math.ceil(last.y + last.height + pad) - y;
    }
    await page.screenshot({
      path: path.join(dest, "observer-" + name + ".png"),
      clip,
      animations: "disabled",
    });
    await writeFile(
      path.join(dest, "observer-" + name + ".json"),
      JSON.stringify({ alt: shot.alt }),
    );
  } finally {
    await page.locator("#capture-highlight").evaluate((e) => e.remove());
  }
}
