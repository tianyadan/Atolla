import { useId } from 'react'

/** 描边书写后填充的循环品牌字标，视觉参考 React Bits Stroke Text。 */
export default function StrokeText({
  text,
  strokeColor = '#ffffff',
  fillColor = '#ffffff',
  className = '',
}) {
  const clipId = `stroke-text-fill-${useId().replace(/[^a-zA-Z0-9_-]/g, '')}`

  return (
    <span className={`stroke-text ${className}`.trim()} role="img" aria-label={text}>
      <svg className="stroke-text__svg" viewBox="0 0 520 128" preserveAspectRatio="xMinYMid meet" aria-hidden="true">
        <defs>
          <clipPath id={clipId} clipPathUnits="userSpaceOnUse">
            <rect className="stroke-text__reveal" x="0" y="0" width="520" height="128" />
          </clipPath>
        </defs>
        <text
          className="stroke-text__outline"
          x="8"
          y="102"
          pathLength="1"
          fill="none"
          stroke={strokeColor}
          strokeWidth="1.6"
          strokeLinejoin="round"
          strokeLinecap="round"
        >
          {text}
        </text>
        <text
          className="stroke-text__fill"
          x="8"
          y="102"
          fill={fillColor}
          clipPath={`url(#${clipId})`}
        >
          {text}
        </text>
      </svg>
    </span>
  )
}
