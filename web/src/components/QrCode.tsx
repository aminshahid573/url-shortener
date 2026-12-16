import { useState } from "react";
import { api } from "../api/client";
import { useResource } from "../hooks/useResource";
import { toDataURL } from "../lib/dataUrl";
import { ErrorMessage } from "./ErrorMessage";

type Format = "png" | "svg";
const sizes = [256, 512, 1024];

export function QrCode({ code }: { code: string }) {
  const [format, setFormat] = useState<Format>("png");
  const [size, setSize] = useState(512);
  // Fetched rather than linked, because the request may need the API key.
  const qr = useResource(`qr:${code}:${format}:${size}`, async (signal) =>
    toDataURL(await api.getQR(code, format, size, signal)),
  );
  const src = qr.data;

  return (
    <section>
      <h2>QR code</h2>
      <div className="qr">
        <div className="qr-image">
          {src && (
            <img
              src={src}
              width={160}
              height={160}
              alt={`QR code for ${code}`}
            />
          )}
        </div>
        <div className="qr-controls">
          <label>
            Format
            <select
              value={format}
              onChange={(e) => {
                setFormat(e.target.value as Format);
              }}
            >
              <option value="png">PNG</option>
              <option value="svg">SVG</option>
            </select>
          </label>
          <label>
            Size
            <select
              value={size}
              onChange={(e) => {
                setSize(Number(e.target.value));
              }}
            >
              {sizes.map((n) => (
                <option key={n} value={n}>
                  {n} px
                </option>
              ))}
            </select>
          </label>
          {src && (
            <a
              className="button quiet"
              href={src}
              download={`${code}.${format}`}
            >
              Download
            </a>
          )}
        </div>
      </div>
      {qr.error !== undefined && <ErrorMessage error={qr.error} />}
    </section>
  );
}
