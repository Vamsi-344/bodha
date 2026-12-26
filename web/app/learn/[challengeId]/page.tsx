import Workspace from "./workspace";

export default async function LearnPage({
  params,
  searchParams,
}: {
  params: Promise<{ challengeId: string }>;
  searchParams: Promise<{ path?: string | string[] }>;
}) {
  const { challengeId } = await params;
  const { path } = await searchParams;
  return (
    <Workspace
      challengeId={challengeId}
      pathId={typeof path === "string" ? path : ""}
    />
  );
}
