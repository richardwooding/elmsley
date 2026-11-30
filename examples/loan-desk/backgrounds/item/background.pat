-- background.pat for "Item"

on openCard
  set item to the current record
  set openLoans to query "loan"
    where itemTag is item.tag and status is "out"
    limit 1
  if item.status is "available" then
    set text "Availability" to "On the shelf at " & item.location
      & ". Can be lent for up to " & plural(orZero(item.maxDays), "day") & "."
  else if item.status is "on-loan" and openLoans is not empty then
    set loan to openLoans[0]
    set text "Availability" to "With " & loan.borrower & " (" & loan.team & "). "
      & dueLabel(loan) & "."
  else if item.status is "repair" then
    set text "Availability" to "Out for repair"
  else
    set text "Availability" to "Not lent out: " & item.status
  end if
  set button "Check out".enabled to item.status is "available"
  set button "Open current loan".enabled to openLoans is not empty

  set history to query "loan"
    where itemTag is item.tag
    order by loanedOn desc
    limit 20
  set table "Loan history" to history
end openCard

on beforeSave
  -- See the note in the Loan background's beforeSave.
  if the current background is not background "item" then
    return
  end if
  set item to the current record
  if not text.startsWith(item.tag, "KIT-") then
    throw "Asset tags start with KIT-, like KIT-016"
  end if
  if item.maxDays is empty or item.maxDays < 1 or item.maxDays > 60 then
    throw "The longest loan must be between 1 and 60 days"
  end if
  if item.status is not "on-loan" then
    set openLoans to query "loan"
      where itemTag is item.tag and status is "out"
      limit 1
    if openLoans is not empty then
      throw item.name & " is still with " & openLoans[0].borrower
        & "; mark the loan returned first"
    end if
  end if
end beforeSave
