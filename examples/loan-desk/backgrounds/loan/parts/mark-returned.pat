on click
  set loan to the current record
  if loan.status is not "out" then
    notify "This loan is already closed"
    return
  end if

  set answer to ask "What condition is the " & loan.itemName & " in? (good, worn or damaged)"
  if answer is empty then
    return
  end if
  set condition to text.lower(text.trim(answer))
  if not (condition is in ["good", "worn", "damaged"]) then
    notify "Please answer good, worn or damaged"
    return
  end if

  set late to -daysLeft(loan)
  set loan.status to "returned"
  set loan.returnedOn to the date
  set loan.returnCondition to condition
  try
    save loan
  catch err
    notify "Could not record the return: " & err.message
    return
  end try

  -- Put the item back on the shelf, or send it for repair.
  set items to query "item" where tag is loan.itemTag limit 1
  if items is empty then
    notify "Return recorded, but there is no item " & loan.itemTag & " to update"
    return
  end if
  set item to items[0]
  if condition is "damaged" then
    set item.status to "repair"
    set item.notes to "Damaged on return from " & loan.borrower & " on "
      & date.format(the date, "D MMM YYYY") & "."
  else
    set item.status to "available"
  end if
  save item

  set message to loan.itemName & " is back from " & loan.borrower
  if late > 0 then
    set message to message & ", " & plural(late, "day") & " late"
  end if
  if condition is "damaged" then
    set message to message & ". It has been sent for repair."
  end if
  notify message
  send openCard
end click
