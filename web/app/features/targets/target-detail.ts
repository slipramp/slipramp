export function targetDetailTab(pathname: string, targetPath: string) {
  if (pathname === `${targetPath}/health`) return "health";
  if (pathname === `${targetPath}/runs`) return "runs";
  if (pathname === `${targetPath}/dependencies`) return "dependencies";
  if (pathname === `${targetPath}/outputs`) return "outputs";
  if (pathname === `${targetPath}/gates`) return "gates";
  if (pathname === `${targetPath}/defaults`) return "defaults";
  if (pathname === `${targetPath}/definition`) return "definition";
  return "overview";
}
