// Длительность WAV из data URL. Нужна панели логов, чтобы показать,
// сколько секунд реально звучала фраза помощника.
export function wavDurationMs(dataUrl: string): number | undefined {
  const comma = dataUrl.indexOf(",");
  if (comma < 0) {
    return undefined;
  }

  let head: string;
  try {
    // Заголовок WAV укладывается в первые сотни байт; весь файл не декодируем.
    head = atob(dataUrl.slice(comma + 1, comma + 1 + 1024));
  } catch {
    return undefined;
  }
  if (head.length < 44) {
    return undefined;
  }

  const bytes = new Uint8Array(head.length);
  for (let index = 0; index < head.length; index += 1) {
    bytes[index] = head.charCodeAt(index);
  }

  const readU32 = (offset: number) =>
    bytes[offset] |
    (bytes[offset + 1] << 8) |
    (bytes[offset + 2] << 16) |
    (bytes[offset + 3] << 24);

  let offset = 12;
  let byteRate = 0;
  let sampleRate = 0;
  while (offset + 8 <= bytes.length) {
    const id = String.fromCharCode(
      bytes[offset],
      bytes[offset + 1],
      bytes[offset + 2],
      bytes[offset + 3],
    );
    const size = readU32(offset + 4);

    if (id === "fmt " && offset + 24 <= bytes.length) {
      sampleRate = readU32(offset + 12);
      byteRate = readU32(offset + 16);
    }
    if (id === "data") {
      if (byteRate > 0) {
        return (size / byteRate) * 1000;
      }
      if (sampleRate > 0) {
        return (size / (sampleRate * 2)) * 1000;
      }
      return undefined;
    }

    offset += 8 + size + (size % 2);
  }
  return undefined;
}
