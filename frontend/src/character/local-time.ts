// Read local civil time anew on every check so DST changes and travel are respected.
export const lateNight = (hour:number) => hour>=23||hour<6;
