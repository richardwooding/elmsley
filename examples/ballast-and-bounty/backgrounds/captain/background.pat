-- One season in the Guild ledger. Seasons are written here by the bridge
-- when a game ends, never edited by hand.

on openCard
  set entry to the current record
  set text "Heading" to entry.captain & " closed the season with "
    & format.money(entry.score, "USD") & ": " & outcomeWords(entry.outcome) & "."
end openCard

function outcomeWords outcome
  if outcome is "chartered" then
    return "earned a Guild charter"
  else if outcome is "grounded" then
    return "fell short of the charter"
  else if outcome is "stranded" then
    return "was stranded, out of money and cargo"
  end if
  return "lost the ship to the sky"
end outcomeWords

on beforeSave
  set entry to the current record
  if entry.score < 0 then
    throw "A final purse cannot be negative"
  end if
end beforeSave
