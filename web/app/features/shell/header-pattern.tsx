import styles from "./header-pattern.module.css";

export function HeaderPattern() {
  return (
    <svg aria-hidden="true" className={styles.pattern} focusable="false">
      <defs>
        <g id="shell-leaf">
          <path d="M0 0Q7-14 31-4Q18 10 0 0" />
          <path d="M0 0Q15-4 31-4Q18 10 0 0" fill="white" opacity=".22" />
        </g>
        <g id="shell-sprig" fill="currentColor">
          <path d="M0 0Q44-30 87-30" stroke="currentColor" strokeWidth="1.5" fill="none" />
          <use href="#shell-leaf" transform="translate(15 -9) rotate(-57) scale(1.2)" />
          <use href="#shell-leaf" transform="translate(28 -15) rotate(30) scale(1.05)" />
          <use href="#shell-leaf" transform="translate(40 -21) rotate(-49)" />
          <use href="#shell-leaf" transform="translate(53 -25) rotate(35) scale(.88)" />
          <use href="#shell-leaf" transform="translate(64 -27) rotate(-37) scale(.8)" />
          <use href="#shell-leaf" transform="translate(78 -29) rotate(4) scale(.84)" />
        </g>
        <g id="shell-flower" fill="currentColor">
          <path id="shell-petal" d="M0 2C-9-6-6-15 0-12C6-15 9-6 0 2" />
          <use href="#shell-petal" transform="rotate(72)" />
          <use href="#shell-petal" transform="rotate(144)" />
          <use href="#shell-petal" transform="rotate(216)" />
          <use href="#shell-petal" transform="rotate(288)" />
          <circle r="3.3" fill="var(--pollen)" />
        </g>
        <path id="shell-glint" d="M0-6Q1-1 5 0Q1 1 0 6Q-1 1-5 0Q-1-1 0-6" />
        <pattern id="shell-garden" patternUnits="userSpaceOnUse" width="720" height="100%">
          <g color="var(--leaf)" opacity=".66">
            <use href="#shell-sprig" transform="translate(6 -19) scale(.78 -.78)" />
            <use href="#shell-sprig" transform="translate(218 75) rotate(-6)" />
            <use href="#shell-sprig" transform="translate(530 -11) rotate(10) scale(.8 -.8)" />
            <use href="#shell-sprig" transform="translate(705 82) scale(-.82 .82)" />
          </g>
          <g color="var(--fern)" opacity=".52">
            <use href="#shell-sprig" transform="translate(189 78) scale(-.78 .78)" />
            <use href="#shell-sprig" transform="translate(441 -13) scale(-.95 -.95)" />
            <use href="#shell-sprig" transform="translate(443 70) rotate(6)" />
          </g>
          <g color="var(--flower)" opacity=".86">
            <use href="#shell-flower" transform="translate(176 5) rotate(-20) scale(.84)" />
            <use href="#shell-flower" transform="translate(319 39) rotate(12) scale(1.24)" />
            <use href="#shell-flower" transform="translate(465 58) rotate(28) scale(.78)" />
            <use href="#shell-flower" transform="translate(605 23) rotate(-20)" />
          </g>
          <g color="var(--blossom)">
            <use href="#shell-flower" transform="translate(94 58) rotate(4) scale(.7)" />
            <use href="#shell-flower" transform="translate(339 53) rotate(12) scale(.62)" />
            <use href="#shell-flower" transform="translate(398 14) rotate(-8) scale(.88)" />
            <use href="#shell-flower" transform="translate(679 48) rotate(25)" />
          </g>
          <g fill="var(--glint)">
            <use href="#shell-glint" x="117" y="11" />
            <use href="#shell-glint" x="246" y="13" />
            <use href="#shell-glint" x="380" y="47" />
            <use href="#shell-glint" x="486" y="24" />
            <use href="#shell-glint" x="569" y="53" />
            <use href="#shell-glint" x="663" y="15" />
            <path
              d="M14 56h1 M139 6h1 M214 51h1 M270 14h1 M319 9h1 M371 56h1 M430 43h1 M503 12h1 M558 47h1 M634 35h1 M697 9h1"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              color="var(--glint)"
            />
          </g>
        </pattern>
      </defs>
      <rect width="100%" height="100%" fill="url(#shell-garden)" />
    </svg>
  );
}
