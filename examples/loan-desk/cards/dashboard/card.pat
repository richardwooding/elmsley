on openCard
  send refresh
end openCard

on refresh
  set today to the date
  set weekOut to date.addDays(today, 7)

  set out to query "loan" where status is "out" order by dueDate
  set overdue to query "loan"
    where status is "out" and dueDate < today
    order by dueDate
  set dueSoon to query "loan"
    where status is "out" and dueDate >= today and dueDate <= weekOut
    order by dueDate
  set available to query "item" where status is "available" order by category, name
  set onLoanItems to query "item" where status is "on-loan"
  set inRepair to query "item" where status is "repair"

  set table "Overdue" to overdue
  set table "Due back this week" to dueSoon
  set table "Available now" to available

  -- How late each overdue loan is, worst first.
  set lateness to []
  repeat for each loan in overdue
    append(lateness, {borrower: loan.borrower, days: -daysLeft(loan)})
  end repeat
  set chart "Days overdue" to lateness

  -- What is out, by category.
  set byCategory to []
  repeat for each category in ["laptop", "tablet", "camera", "audio", "lighting", "projector", "accessory"]
    set n to 0
    repeat for each loan in out
      if loan.category is category then
        set n to n + 1
      end if
    end repeat
    if n > 0 then
      append(byCategory, {category: category, loans: n})
    end if
  end repeat
  set chart "On loan by category" to byCategory

  set valueOut to 0
  repeat for each item in onLoanItems
    set valueOut to valueOut + orZero(item.value)
  end repeat

  set text "Headline" to date.format(today, "dddd D MMMM YYYY") & ": "
    & plural(out.length, "item") & " out (" & format.money(valueOut, "GBP")
    & " of kit), " & overdue.length & " overdue, "
    & dueSoon.length & " due back this week, " & available.length
    & " on the shelf, " & inRepair.length & " in repair."
  set button "Remind everyone overdue".enabled to overdue is not empty
end refresh
