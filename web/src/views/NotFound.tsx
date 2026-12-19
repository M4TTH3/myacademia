import { Bar } from "../components/Bar.tsx";

export function NotFound() {
  return (
    <>
      <Bar here="Not found" />
      <div className="page">
        <div className="page-error">
          <h1>There is no page here</h1>
          <p>Check the address, or go back to your files.</p>
          <p><a href="/files/">Go to your files</a></p>
        </div>
      </div>
    </>
  );
}
