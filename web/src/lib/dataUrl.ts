/**
 * Reads a blob into a data: URL. Unlike an object URL it never has to be
 * freed, which keeps components that show fetched images simple.
 */
export function toDataURL(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      resolve(reader.result as string);
    };
    reader.onerror = () => {
      reject(reader.error ?? new Error("could not read the image"));
    };
    reader.readAsDataURL(blob);
  });
}
