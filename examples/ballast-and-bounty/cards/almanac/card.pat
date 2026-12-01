-- The almanac: the rules, a guide to the islands, and the whole ledger.

on openCard
  set text "rules" to "You have " & seasonLength() & " days, the airship Wren, "
    & money(startingCash()) & " and a hold for " & startingHold() & " crates. "
    & "Each island makes some goods cheaply and pays well for others; prices also "
    & "drift a fifth either way each visit, and rumours of shortages and gluts come "
    & "true for a few days. Buy, sail, sell. Neighbouring islands are a day apart, "
    & "the rest two, and lift gas costs more the more you carry. Each day aloft may bring "
    & "a squall (hull damage, lost cargo), sky raiders (pay their toll or fight), or "
    & "drifting salvage. Repair the hull at $6 a point; a hull at 0% is a wreck. "
    & "Expand the hold up to three times. On the last day press Finish and record your score "
    & "(or end the game early): end with " & money(charterTarget())
    & " or more to win a Guild charter."
  set rows to []
  repeat for each p in ports()
    set makes to []
    set wants to []
    repeat for each g in goods()
      if factor(p, g) < 0.9 then
        append(makes, goodName(g))
      else if factor(p, g) > 1.25 then
        append(wants, goodName(g))
      end if
    end repeat
    append(
      rows,
      {
        island: portName(p),
        makes: text.join(makes, ", "),
        wants: text.join(wants, ", "),
        fromHalcyon: plural(sailDays("halcyon", p), "day"),
      },
    )
  end repeat
  set table "islands" to rows
  set table "full-ledger" to query "captain" order by score desc
end openCard
